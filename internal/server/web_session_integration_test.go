package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/1-Million-Club/one-million-backend/internal/identity"
	"github.com/1-Million-Club/one-million-backend/internal/server"
	"github.com/1-Million-Club/one-million-backend/internal/testdb"
)

// A browser signs in, refreshes and signs out without the refresh token ever
// being in a response body.
func TestWebSession(t *testing.T) {
	pool := testdb.New(t)
	if _, err := pool.Exec(t.Context(),
		`INSERT INTO member (name, phone, username, intake_year) VALUES ('Test Member', '+233240000099', 'Steady Kente 99', 2026)`); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	sender := &identity.FakeSender{}
	ids := identity.NewService(identity.Options{
		DB: pool, Sender: sender, Now: func() time.Time { return now },
		TokenSecret: []byte(strings.Repeat("t", 32)), HashSecret: []byte(strings.Repeat("h", 32)),
	})
	h, logs := newServer(t, server.Deps{DB: pool, Auth: ids, App: server.AppHandlers{IdentityHandlers: identity.NewHandlers(ids, true)}})

	type reply struct {
		code   int
		body   string
		cookie *http.Cookie
		tokens struct{ AccessToken, RefreshToken, ClaimToken string }
	}
	send := func(path, bearer, body string, web bool, cookie *http.Cookie) reply {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1"+path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if web {
			req.Header.Set("X-Client", "web")
		}
		if cookie != nil {
			req.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		out := reply{code: rec.Code, body: rec.Body.String()}
		res := rec.Result()
		defer func() { _ = res.Body.Close() }()
		for _, c := range res.Cookies() {
			if c.Name == identity.RefreshCookie {
				out.cookie = c
			}
		}
		if rec.Body.Len() > 0 {
			var flat struct {
				AccessToken, RefreshToken, ClaimToken string
				Session                               struct{ AccessToken, RefreshToken string }
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &flat); err != nil {
				t.Fatal(err)
			}
			out.tokens.AccessToken = flat.AccessToken + flat.Session.AccessToken
			out.tokens.RefreshToken = flat.RefreshToken + flat.Session.RefreshToken
			out.tokens.ClaimToken = flat.ClaimToken
		}
		return out
	}
	verify := func(web bool) reply {
		t.Helper()
		now = now.Add(2 * time.Minute)
		if r := send("/auth/otp-requests", "", `{"phone":"+233240000099"}`, web, nil); r.code != http.StatusAccepted {
			t.Fatalf("code request: %d %s", r.code, r.body)
		}
		return send("/auth/otp-verifications", "", `{"phone":"+233240000099","code":"`+sender.Last().Code+`"}`, web, nil)
	}
	inCookie := func(step string, r reply) {
		t.Helper()
		c := r.cookie
		if r.code != http.StatusOK || c == nil || c.Value == "" || r.tokens.AccessToken == "" {
			t.Fatalf("%s: %d, cookie set: %t", step, r.code, c != nil)
		}
		if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/api/v1/auth" ||
			c.MaxAge <= 0 || c.MaxAge > int(identity.SessionTTL.Seconds()) {
			t.Errorf("%s: cookie is %+v", step, c)
		}
		if strings.Contains(r.body, "refreshToken") || strings.Contains(r.body, c.Value) {
			t.Errorf("%s: the body carries the refresh token", step)
		}
	}

	first := verify(true)
	if first.tokens.ClaimToken == "" || first.cookie != nil {
		t.Fatalf("first sign-in: %d %s", first.code, first.body)
	}
	claimed := send("/claim/confirmations", first.tokens.ClaimToken, "", true, nil)
	inCookie("claim", claimed)

	signedIn := verify(true)
	inCookie("sign-in", signedIn)
	// Even without the header, a token from the cookie stays in the cookie.
	next := send("/auth/token-refreshes", "", "", false, signedIn.cookie)
	inCookie("refresh", next)
	if next.cookie.Value == signedIn.cookie.Value {
		t.Error("the refresh token didn't rotate")
	}

	out := send("/auth/logouts", next.tokens.AccessToken, "", true, next.cookie)
	if out.code != http.StatusNoContent || out.cookie == nil || out.cookie.MaxAge >= 0 || out.cookie.Value != "" {
		t.Errorf("logout: %d, cookie %+v", out.code, out.cookie)
	}
	if r := send("/auth/token-refreshes", "", "", true, next.cookie); r.code != http.StatusUnauthorized {
		t.Errorf("refresh after logout: %d", r.code)
	}
	if r := send("/auth/token-refreshes", "", "", true, nil); r.code != http.StatusUnauthorized {
		t.Errorf("refresh with nothing: %d %s", r.code, r.body)
	}

	// A phone app still gets JSON, and no cookie.
	phone := verify(false)
	if phone.cookie != nil || phone.tokens.RefreshToken == "" {
		t.Fatalf("phone sign-in: %d, cookie set: %t", phone.code, phone.cookie != nil)
	}
	body := `{"refreshToken":"` + phone.tokens.RefreshToken + `"}`
	r := send("/auth/token-refreshes", "", body, false, nil)
	if r.code != http.StatusOK || r.cookie != nil || r.tokens.RefreshToken == "" {
		t.Fatalf("phone refresh: %d, cookie set: %t", r.code, r.cookie != nil)
	}
	// A browser holding a token from before the cookie moves over.
	inCookie("moving to the cookie", send("/auth/token-refreshes", "", `{"refreshToken":"`+r.tokens.RefreshToken+`"}`, true, nil))

	for _, secret := range []string{claimed.cookie.Value, signedIn.cookie.Value, next.cookie.Value} {
		if strings.Contains(logs.String(), secret) {
			t.Error("the log contains a refresh token")
		}
	}
}
