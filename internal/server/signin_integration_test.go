package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/1-Million-Club/one-million-backend/internal/contributions"
	"github.com/1-Million-Club/one-million-backend/internal/identity"
	"github.com/1-Million-Club/one-million-backend/internal/leaderboard"
	"github.com/1-Million-Club/one-million-backend/internal/learn"
	"github.com/1-Million-Club/one-million-backend/internal/members"
	"github.com/1-Million-Club/one-million-backend/internal/notify"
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
	inbox, err := notify.NewService(notify.Options{DB: pool})
	if err != nil {
		t.Fatal(err)
	}
	h, logs := newServer(t, server.Deps{DB: pool, Auth: ids, App: server.AppHandlers{
		IdentityHandlers:      identity.NewHandlers(ids, true),
		MembersHandlers:       members.NewHandlers(members.NewService(members.Options{DB: pool})),
		ContributionsHandlers: contributions.NewHandlers(contributions.NewService(contributions.Options{DB: pool})),
		LeaderboardHandlers:   leaderboard.NewHandlers(leaderboard.NewService(pool, nil)),
		NotifyHandlers:        notify.NewHandlers(inbox),
		LearnHandlers:         learn.NewHandlers(learn.NewService(pool, nil, nil)),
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

	if rec = doAs(t, h, sess.AccessToken, http.MethodGet, "/api/v1/me", ""); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"displayName":"Steady Kente 99"`) || strings.Contains(rec.Body.String(), "Test Member") ||
		!strings.Contains(rec.Body.String(), `"phone":"+233240000099"`) {
		t.Fatalf("me: %d %s", rec.Code, rec.Body.String())
	}
	if rec = doAs(t, h, sess.AccessToken, http.MethodPatch, "/api/v1/me", `{"username":"Kola 7","showRealName":true}`); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"displayName":"Test M."`) || !strings.Contains(rec.Body.String(), `"username":"Kola 7"`) {
		t.Fatalf("update me: %d %s", rec.Code, rec.Body.String())
	}
	if rec = doAs(t, h, sess.AccessToken, http.MethodPost, "/api/v1/me/avatar-shuffles", ""); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"avatarSeed":"`) {
		t.Fatalf("shuffle: %d %s", rec.Code, rec.Body.String())
	}
	if rec = doAs(t, h, sess.AccessToken, http.MethodGet, "/api/v1/leaderboard", ""); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"state":"live"`) || !strings.Contains(rec.Body.String(), `"entries":[]`) {
		t.Fatalf("leaderboard: %d %s", rec.Code, rec.Body.String())
	}
	if rec = doAs(t, h, sess.AccessToken, http.MethodGet, "/api/v1/leaderboard?month=2999-01", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("future leaderboard: %d %s", rec.Code, rec.Body.String())
	}

	rec = doAs(t, h, sess.AccessToken, http.MethodPut, "/api/v1/me/target", `{"targetMonth":"2040-06"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"targetMonth":"2040-06"`) ||
		!strings.Contains(rec.Body.String(), `"amountMinor":100000000`) {
		t.Fatalf("set target: %d %s", rec.Code, rec.Body.String())
	}
	if rec = doAs(t, h, sess.AccessToken, http.MethodPut, "/api/v1/me/target", `{"targetMonth":"2040-6"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad month: %d %s", rec.Code, rec.Body.String())
	}

	rec = doAs(t, h, sess.AccessToken, http.MethodPost, "/api/v1/contributions",
		`{"type":"savings","amount":{"amountMinor":25000,"currency":"GHS"},"contributionDate":"2026-12-01","institution":"Databank"}`)
	var entry struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	decode(t, rec.Body.Bytes(), &entry)
	if rec.Code != http.StatusCreated || entry.Status != "recorded" || !strings.Contains(rec.Body.String(), `"evidence":[]`) {
		t.Fatalf("create contribution: %d %s", rec.Code, rec.Body.String())
	}
	if rec = doAs(t, h, sess.AccessToken, http.MethodGet, "/api/v1/contributions?limit=10", ""); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), entry.ID) {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}
	if rec = doAs(t, h, sess.AccessToken, http.MethodGet, "/api/v1/me/dashboard", ""); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"totalCounted":{"amountMinor":25000`) || !strings.Contains(rec.Body.String(), `"needsAttention":[]`) ||
		!strings.Contains(rec.Body.String(), `"targetMonth":"2040-06"`) {
		t.Fatalf("dashboard: %d %s", rec.Code, rec.Body.String())
	}
	if rec = doAs(t, h, sess.AccessToken, http.MethodPost, "/api/v1/contributions/"+entry.ID+"/withdrawals", ""); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"status":"withdrawn"`) {
		t.Fatalf("withdraw: %d %s", rec.Code, rec.Body.String())
	}
	if rec = doAs(t, h, sess.AccessToken, http.MethodPost, "/api/v1/contributions/"+entry.ID+"/withdrawals", ""); rec.Code != http.StatusConflict {
		t.Fatalf("second withdraw: %d %s", rec.Code, rec.Body.String())
	}
	// No bucket is set up here, so uploads say so instead of failing oddly.
	if rec = doAs(t, h, sess.AccessToken, http.MethodPost, "/api/v1/evidence/upload-urls",
		`{"mimeType":"image/jpeg","sizeBytes":1200,"sha256":"`+strings.Repeat("ab", 32)+`"}`); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("upload without storage: %d %s", rec.Code, rec.Body.String())
	}

	if rec = doAs(t, h, sess.AccessToken, http.MethodPut, "/api/v1/me/device", `{"token":"fcm-secret-token","platform":"ios"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("register device: %d %s", rec.Code, rec.Body.String())
	}
	if rec = doAs(t, h, sess.AccessToken, http.MethodPatch, "/api/v1/me/notification-preferences", `{"monthlyNudge":false}`); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"monthlyNudge":false`) || !strings.Contains(rec.Body.String(), `"leaderboardFinal":true`) {
		t.Fatalf("preferences: %d %s", rec.Code, rec.Body.String())
	}
	if rec = doAs(t, h, sess.AccessToken, http.MethodGet, "/api/v1/learn/items", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("learn: %d %s", rec.Code, rec.Body.String())
	}
	if rec = doAs(t, h, sess.AccessToken, http.MethodGet, "/api/v1/learn/items/"+entry.ID, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("learn item: %d %s", rec.Code, rec.Body.String())
	}
	var noteID string
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO notification (member_id, type, title, body) SELECT id, 'monthly_nudge', 'T', 'B' FROM member RETURNING id`).Scan(&noteID); err != nil {
		t.Fatal(err)
	}
	if rec = doAs(t, h, sess.AccessToken, http.MethodGet, "/api/v1/notifications", ""); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), noteID) || !strings.Contains(rec.Body.String(), `"unreadCount":1`) {
		t.Fatalf("inbox: %d %s", rec.Code, rec.Body.String())
	}
	if rec = doAs(t, h, sess.AccessToken, http.MethodPost, "/api/v1/notifications/"+noteID+"/reads", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("read: %d %s", rec.Code, rec.Body.String())
	}
	for query, want := range map[string]int{
		"?status=read": 1, "?status=unread": 0, "?from=2000-01-01&to=2000-01-02": 0, "?from=2000-01-01": 1,
	} {
		if rec = doAs(t, h, sess.AccessToken, http.MethodGet, "/api/v1/notifications"+query, ""); rec.Code != http.StatusOK ||
			strings.Count(rec.Body.String(), noteID) != want {
			t.Fatalf("inbox %s: %d %s", query, rec.Code, rec.Body.String())
		}
	}
	if rec = doAs(t, h, sess.AccessToken, http.MethodGet, "/api/v1/notifications?status=old", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad status: %d", rec.Code)
	}
	if rec = doAs(t, h, sess.AccessToken, http.MethodPost, "/api/v1/notifications/reads", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("read all: %d %s", rec.Code, rec.Body.String())
	}
	if rec = doAs(t, h, sess.AccessToken, http.MethodGet, "/api/v1/me/dashboard", ""); !strings.Contains(rec.Body.String(), `"unreadNotifications":0`) {
		t.Fatalf("dashboard unread: %d %s", rec.Code, rec.Body.String())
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

	for _, secret := range []string{code, sess.AccessToken, sess.RefreshToken, verified.ClaimToken, "+233240000099", "fcm-secret-token"} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("the log contains a code, token or phone number")
		}
	}
}
