package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/1-Million-Club/one-million-backend/internal/identity"
	"github.com/1-Million-Club/one-million-backend/internal/members"
	"github.com/1-Million-Club/one-million-backend/internal/server"
	"github.com/1-Million-Club/one-million-backend/internal/testdb"
)

// The whole sign-in path over HTTP with the real service: claim, confirm,
// use the token, refresh, log out.
func TestSignInOverHTTP(t *testing.T) {
	pool := testdb.New(t)
	if _, err := pool.Exec(context.Background(),
		`INSERT INTO member (name, phone, username, intake_year) VALUES ('Test Member', '+233240000099', 'Steady Kente 99', 2026)`); err != nil {
		t.Fatal(err)
	}
	sender := &identity.FakeSender{}
	ids := identity.NewService(identity.Options{
		DB: pool, Sender: sender,
		TokenSecret: []byte(strings.Repeat("t", 32)), HashSecret: []byte(strings.Repeat("h", 32)),
	})
	h, logs := newServer(t, server.Deps{DB: pool, Auth: ids, App: server.AppHandlers{
		IdentityHandlers: identity.NewHandlers(ids),
		MembersHandlers:  members.NewHandlers(members.NewService(members.Options{DB: pool})),
	}})

	decode := func(t *testing.T, body []byte, v any) {
		t.Helper()
		if err := json.Unmarshal(body, v); err != nil {
			t.Fatalf("decoding %s: %v", body, err)
		}
	}

	rec := doAs(t, h, "", http.MethodPost, "/api/v1/auth/otp-requests", `{"phone":"+233240000099"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("otp request: %d %s", rec.Code, rec.Body.String())
	}
	code := sender.Last().Code

	rec = doAs(t, h, "", http.MethodPost, "/api/v1/auth/otp-verifications", `{"phone":"+233240000099","code":"`+code+`"}`)
	var verified struct {
		Outcome    string `json:"outcome"`
		ClaimToken string `json:"claimToken"`
	}
	decode(t, rec.Body.Bytes(), &verified)
	if rec.Code != http.StatusOK || verified.Outcome != "claim_required" {
		t.Fatalf("verify: %d %s", rec.Code, rec.Body.String())
	}

	rec = doAs(t, h, verified.ClaimToken, http.MethodGet, "/api/v1/claim", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"cohortYear":2026`) {
		t.Fatalf("get claim: %d %s", rec.Code, rec.Body.String())
	}

	rec = doAs(t, h, verified.ClaimToken, http.MethodPost, "/api/v1/claim/confirmations", "")
	var sess struct {
		AccessToken  string `json:"accessToken"`
		RefreshToken string `json:"refreshToken"`
	}
	decode(t, rec.Body.Bytes(), &sess)
	if rec.Code != http.StatusOK || sess.AccessToken == "" {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body.String())
	}

	// /me isn't built yet: a 501 means the token got past the auth check.
	if rec = doAs(t, h, sess.AccessToken, http.MethodGet, "/api/v1/me", ""); rec.Code != http.StatusNotImplemented {
		t.Fatalf("me: %d %s", rec.Code, rec.Body.String())
	}

	rec = doAs(t, h, sess.AccessToken, http.MethodPut, "/api/v1/me/target", `{"targetMonth":"2040-06"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"targetMonth":"2040-06"`) ||
		!strings.Contains(rec.Body.String(), `"amountMinor":100000000`) {
		t.Fatalf("set target: %d %s", rec.Code, rec.Body.String())
	}
	if rec = doAs(t, h, sess.AccessToken, http.MethodPut, "/api/v1/me/target", `{"targetMonth":"2040-6"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad month: %d %s", rec.Code, rec.Body.String())
	}

	rec = doAs(t, h, "", http.MethodPost, "/api/v1/auth/token-refreshes", `{"refreshToken":"`+sess.RefreshToken+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh: %d %s", rec.Code, rec.Body.String())
	}
	decode(t, rec.Body.Bytes(), &sess)

	if rec = doAs(t, h, sess.AccessToken, http.MethodPost, "/api/v1/auth/logouts", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("logout: %d %s", rec.Code, rec.Body.String())
	}
	rec = doAs(t, h, "", http.MethodPost, "/api/v1/auth/token-refreshes", `{"refreshToken":"`+sess.RefreshToken+`"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("refresh after logout: %d", rec.Code)
	}

	for _, secret := range []string{code, sess.AccessToken, sess.RefreshToken, verified.ClaimToken, "+233240000099"} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("the log contains a code, token or phone number")
		}
	}
}
