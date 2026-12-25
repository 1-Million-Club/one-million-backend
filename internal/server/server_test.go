package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/1-Million-Club/one-million-backend/internal/adminauth"
	"github.com/1-Million-Club/one-million-backend/internal/api/appapi"
	"github.com/1-Million-Club/one-million-backend/internal/identity"
	"github.com/1-Million-Club/one-million-backend/internal/server"
)

// fakeAdminAuth accepts the cookie "good-cookie".
type fakeAdminAuth struct{}

func (fakeAdminAuth) Authenticate(_ context.Context, token string, _ adminauth.Client) (adminauth.Admin, error) {
	if token != "good-cookie" {
		return adminauth.Admin{}, adminauth.ErrUnauthorized
	}
	return adminauth.Admin{ID: "0193f0a0-0000-7000-8000-000000000001", Email: "reviewer@example.com", Name: "Test Reviewer", Role: "reviewer"}, nil
}

// fakeAuth accepts "member-token" as a member and "claim-token" as a claim.
type fakeAuth struct{}

func (fakeAuth) Authenticate(raw, want string) (identity.Principal, error) {
	kinds := map[string]string{"member-token": identity.KindMember, "claim-token": identity.KindClaim}
	if kinds[raw] != want {
		return identity.Principal{}, identity.ErrUnauthorized
	}
	return identity.Principal{MemberID: "m1", SessionID: 1, Kind: want}, nil
}

type fakeDB struct{ err error }

func (f fakeDB) Ping(context.Context) error { return f.err }

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	TraceID string `json:"traceId"`
	Details []struct {
		Field string `json:"field"`
		Code  string `json:"code"`
	} `json:"details"`
}

func newServer(t *testing.T, d server.Deps) (http.Handler, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	d.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
	if d.Auth == nil {
		d.Auth = fakeAuth{}
	}
	h, err := server.New(d)
	if err != nil {
		t.Fatalf("building server: %v", err)
	}
	return h, &logs
}

func do(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return doAs(t, h, "member-token", method, path, body)
}

// doAs sends the request with a bearer token ("" for none).
func doAs(t *testing.T, h http.Handler, token, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequestWithContext(t.Context(), method, path, r)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeError(t *testing.T, rec *httptest.ResponseRecorder) apiError {
	t.Helper()
	var e apiError
	if err := json.Unmarshal(rec.Body.Bytes(), &e); err != nil {
		t.Fatalf("body is not an ApiError: %v (%s)", err, rec.Body.String())
	}
	if e.Code == "" || e.TraceID == "" {
		t.Fatalf("ApiError missing code or traceId: %s", rec.Body.String())
	}
	if got := rec.Header().Get("X-Request-Id"); got != e.TraceID {
		t.Errorf("traceId %q doesn't match X-Request-Id %q", e.TraceID, got)
	}
	return e
}

func TestHealth(t *testing.T) {
	t.Run("livez is always ok", func(t *testing.T) {
		h, _ := newServer(t, server.Deps{})
		if rec := do(t, h, http.MethodGet, "/livez", ""); rec.Code != http.StatusOK {
			t.Fatalf("status = %d", rec.Code)
		}
	})
	t.Run("readyz is ok when the database answers", func(t *testing.T) {
		h, _ := newServer(t, server.Deps{DB: fakeDB{}})
		if rec := do(t, h, http.MethodGet, "/readyz", ""); rec.Code != http.StatusOK {
			t.Fatalf("status = %d", rec.Code)
		}
	})
	t.Run("readyz is 503 when the database is down", func(t *testing.T) {
		h, _ := newServer(t, server.Deps{DB: fakeDB{err: errors.New("connection refused")}})
		rec := do(t, h, http.MethodGet, "/readyz", "")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d", rec.Code)
		}
		if e := decodeError(t, rec); e.Code != "not_ready" {
			t.Errorf("code = %q", e.Code)
		}
	})
}

func TestAPI_Errors(t *testing.T) {
	h, logs := newServer(t, server.Deps{DB: fakeDB{}})

	t.Run("a valid request reaches the stub and gets not_implemented", func(t *testing.T) {
		rec := do(t, h, http.MethodPost, "/api/v1/auth/otp-requests", `{"phone":"+233241234567"}`)
		if rec.Code != http.StatusNotImplemented {
			t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
		}
		if e := decodeError(t, rec); e.Code != "not_implemented" {
			t.Errorf("code = %q", e.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("Cache-Control = %q, want no-store", got)
		}
	})

	t.Run("a field breaking the spec is refused without echoing its value", func(t *testing.T) {
		rec := do(t, h, http.MethodPost, "/api/v1/auth/otp-verifications", `{"phone":"+233241234567","code":"12ab"}`)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
		}
		e := decodeError(t, rec)
		if e.Code != "validation_failed" {
			t.Errorf("code = %q", e.Code)
		}
		if len(e.Details) == 0 || e.Details[0].Field != "code" || e.Details[0].Code != "bad_format" {
			t.Errorf("details = %+v, want code/bad_format", e.Details)
		}
		if strings.Contains(rec.Body.String(), "12ab") || strings.Contains(logs.String(), "12ab") {
			t.Error("the submitted code appears in the response or logs")
		}
	})

	t.Run("a missing required field is named", func(t *testing.T) {
		rec := do(t, h, http.MethodPost, "/api/v1/auth/otp-requests", `{}`)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d", rec.Code)
		}
		e := decodeError(t, rec)
		if len(e.Details) == 0 || e.Details[0].Code != "required" {
			t.Errorf("details = %+v, want a required error", e.Details)
		}
	})

	t.Run("malformed JSON is a validation error", func(t *testing.T) {
		rec := do(t, h, http.MethodPost, "/api/v1/auth/otp-requests", `{"phone":`)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d", rec.Code)
		}
		decodeError(t, rec)
	})

	t.Run("a huge body is refused", func(t *testing.T) {
		big := `{"phone":"+233241234567","pad":"` + strings.Repeat("x", 300<<10) + `"}`
		rec := do(t, h, http.MethodPost, "/api/v1/auth/otp-requests", big)
		if rec.Code != http.StatusRequestEntityTooLarge && rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d", rec.Code)
		}
		decodeError(t, rec)
	})

	t.Run("unknown routes are a not_found ApiError", func(t *testing.T) {
		for _, path := range []string{"/nope", "/api/v1/nope", "/admin/v1/nope"} {
			rec := do(t, h, http.MethodGet, path, "")
			if rec.Code != http.StatusNotFound {
				t.Errorf("%s: status = %d", path, rec.Code)
				continue
			}
			if e := decodeError(t, rec); e.Code != "not_found" {
				t.Errorf("%s: code = %q", path, e.Code)
			}
		}
	})

	t.Run("admin routes are mounted", func(t *testing.T) {
		rec := doAs(t, h, "", http.MethodGet, "/admin/v1/review-queue", "")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("access log has the route pattern, not the path", func(t *testing.T) {
		logs.Reset()
		do(t, h, http.MethodGet, "/api/v1/contributions/0193f0a0-0000-7000-8000-000000000001", "")
		if !strings.Contains(logs.String(), `"route":"/api/v1/contributions/{contributionId}"`) {
			t.Errorf("log = %s", logs.String())
		}
		if strings.Contains(logs.String(), "0193f0a0-0000-7000-8000-000000000001") {
			t.Error("the contribution id appears in the log")
		}
	})
}

type panicky struct{ appapi.StrictUnimplemented }

func (panicky) GetMe(context.Context, appapi.GetMeRequestObject) (appapi.GetMeResponseObject, error) {
	panic("boom")
}

func TestAPI_PanicBecomesInternalError(t *testing.T) {
	h, logs := newServer(t, server.Deps{App: panicky{}})
	rec := do(t, h, http.MethodGet, "/api/v1/me", "")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", rec.Code)
	}
	if e := decodeError(t, rec); e.Code != "internal" || strings.Contains(rec.Body.String(), "boom") {
		t.Errorf("body = %s", rec.Body.String())
	}
	if !strings.Contains(logs.String(), "boom") {
		t.Error("panic not logged")
	}
}

func TestAPI_Tokens(t *testing.T) {
	h, _ := newServer(t, server.Deps{})

	cases := []struct {
		name, token, method, path, body string
		want                            int
	}{
		{"sign-in needs no token", "", http.MethodPost, "/api/v1/auth/otp-requests", `{"phone":"+233241234567"}`, http.StatusNotImplemented},
		{"member route without a token", "", http.MethodGet, "/api/v1/me", "", http.StatusUnauthorized},
		{"member route with a bad token", "nonsense", http.MethodGet, "/api/v1/me", "", http.StatusUnauthorized},
		{"member route with a claim token", "claim-token", http.MethodGet, "/api/v1/me", "", http.StatusUnauthorized},
		{"member route with a member token", "member-token", http.MethodGet, "/api/v1/me", "", http.StatusNotImplemented},
		{"claim route with a member token", "member-token", http.MethodGet, "/api/v1/claim", "", http.StatusUnauthorized},
		{"claim route with a claim token", "claim-token", http.MethodGet, "/api/v1/claim", "", http.StatusNotImplemented},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := doAs(t, h, c.token, c.method, c.path, c.body)
			if rec.Code != c.want {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, c.want, rec.Body.String())
			}
			if c.want == http.StatusUnauthorized && decodeError(t, rec).Code != "unauthorized" {
				t.Errorf("body = %s", rec.Body.String())
			}
		})
	}
}

func TestAdmin_Cookies(t *testing.T) {
	h, _ := newServer(t, server.Deps{
		AdminAuth: fakeAdminAuth{},
		Admin:     server.AdminHandlers{Handlers: adminauth.NewHandlers(nil, false)},
	})

	send := func(t *testing.T, cookie, token, method, path string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), method, path, nil)
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: adminauth.CookieName, Value: cookie})
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	cases := []struct {
		name, cookie, token string
		want                int
		code                string
	}{
		{"no cookie", "", "", http.StatusUnauthorized, "unauthorized"},
		{"a member's app token", "", "member-token", http.StatusForbidden, "forbidden"},
		{"a dead cookie", "old-cookie", "", http.StatusUnauthorized, "unauthorized"},
		{"a good cookie", "good-cookie", "", http.StatusNotImplemented, "not_implemented"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := send(t, c.cookie, c.token, http.MethodGet, "/admin/v1/review-queue")
			if rec.Code != c.want || decodeError(t, rec).Code != c.code {
				t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
			}
		})
	}

	t.Run("a dead cookie is cleared", func(t *testing.T) {
		rec := send(t, "old-cookie", "", http.MethodGet, "/admin/v1/me")
		if sc := rec.Header().Get("Set-Cookie"); !strings.Contains(sc, adminauth.CookieName+"=;") || !strings.Contains(sc, "Max-Age=0") {
			t.Errorf("Set-Cookie = %q", sc)
		}
	})

	t.Run("me returns the reviewer", func(t *testing.T) {
		rec := send(t, "good-cookie", "", http.MethodGet, "/admin/v1/me")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"role":"reviewer"`) {
			t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
		}
	})
}
