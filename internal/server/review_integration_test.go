package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/1-Million-Club/one-million-backend/internal/adminauth"
	"github.com/1-Million-Club/one-million-backend/internal/contributions"
	"github.com/1-Million-Club/one-million-backend/internal/server"
	"github.com/1-Million-Club/one-million-backend/internal/storage"
	"github.com/1-Million-Club/one-million-backend/internal/testdb"
)

// A reviewer signs in, clears the queue and opens a file, all over HTTP.
func TestReviewOverHTTP(t *testing.T) {
	pool := testdb.New(t)
	bg := context.Background()
	if err := adminauth.AddReviewer(bg, pool, "ama@example.com", "Ama Reviewer"); err != nil {
		t.Fatal(err)
	}
	var member string
	if err := pool.QueryRow(bg, `INSERT INTO member (name, phone, username, intake_year)
		VALUES ('Test Member', '+233240000098', 'Steady Kente 98', 2026) RETURNING id`).Scan(&member); err != nil {
		t.Fatal(err)
	}
	// An entry waiting for review, with one uploaded file.
	seed := func(hash byte) (entry, file string) {
		t.Helper()
		if err := pool.QueryRow(bg, `INSERT INTO contribution (member_id, type, amount_minor, contribution_date, status, source)
			VALUES ($1, 'savings', 1500, '2026-12-01', 'pending', 'app') RETURNING id`, member).Scan(&entry); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(bg, `INSERT INTO evidence (member_id, object_key, mime_type, size_bytes, sha256, uploaded_at)
			VALUES ($1, 'evidence/test', 'image/jpeg', 10, $2, now()) RETURNING id`, member, append(make([]byte, 31), hash)).Scan(&file); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(bg, `INSERT INTO contribution_evidence_link (contribution_id, evidence_id, member_id, actor_kind, by_member_id)
			VALUES ($1, $2, $3, 'member', $3)`, entry, file, member); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(bg, `INSERT INTO review (contribution_id, round, submitted_type, submitted_amount_minor, submitted_currency_code,
			submitted_contribution_date) VALUES ($1, 1, 'savings', 1500, 'GHS', '2026-12-01')`, entry); err != nil {
			t.Fatal(err)
		}
		return entry, file
	}
	first, file := seed(1)
	second, _ := seed(2)
	third, _ := seed(3)

	admins := adminauth.NewService(adminauth.Options{DB: pool, HashSecret: []byte(strings.Repeat("h", 32)),
		Google: adminauth.FakeVerifier{"tok": {Sub: "g-ama", Email: "ama@example.com", EmailVerified: true}}})
	svc := contributions.NewService(contributions.Options{DB: pool, Store: &storage.Fake{}})
	h, _ := newServer(t, server.Deps{DB: pool, AdminAuth: admins, Admin: server.AdminHandlers{
		Handlers: adminauth.NewHandlers(admins, false), ReviewHandlers: contributions.NewReviewHandlers(svc),
	}})

	var cookie *http.Cookie
	send := func(method, path, body string, want int, contains ...string) string {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), method, "/admin/v1"+path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body.String())
		}
		for _, c := range contains {
			if !strings.Contains(rec.Body.String(), c) {
				t.Errorf("%s %s: no %s in %s", method, path, c, rec.Body.String())
			}
		}
		if cs := rec.Result().Cookies(); len(cs) > 0 { //nolint:bodyclose // a recorder's body needs no closing
			cookie = cs[0]
		}
		return rec.Body.String()
	}

	send(http.MethodPost, "/contributions/"+first+"/approvals", "", http.StatusUnauthorized)
	send(http.MethodPost, "/auth/google-sessions", `{"idToken":"tok"}`, http.StatusOK)

	send(http.MethodGet, "/review-queue?limit=2", "", http.StatusOK, `"totalWaiting":3`, `"nextCursor"`, first, `"name":"Test Member"`)
	send(http.MethodGet, "/review-queue/"+first, "", http.StatusOK, `"previousRounds":[]`, file)
	send(http.MethodGet, "/evidence/"+file+"/view-url", "", http.StatusOK, `"url"`)

	// Approve with no body, approve with a fix, reject.
	send(http.MethodPost, "/contributions/"+first+"/approvals", "", http.StatusOK, `"status":"approved"`)
	send(http.MethodPost, "/contributions/"+first+"/approvals", "", http.StatusConflict, "invalid_state")
	send(http.MethodPost, "/contributions/"+second+"/approvals", `{"correction":{"reason":"only a reason"}}`, http.StatusBadRequest)
	send(http.MethodPost, "/contributions/"+second+"/approvals",
		`{"correction":{"amount":{"amountMinor":150000,"currency":"GHS"},"reason":"Missing zeros"}}`, http.StatusOK)
	send(http.MethodPost, "/contributions/"+third+"/rejections", `{"reasonCode":"nonsense"}`, http.StatusBadRequest)
	send(http.MethodPost, "/contributions/"+third+"/rejections", `{"reasonCode":"unreadable"}`, http.StatusOK, `"status":"rejected"`)
	send(http.MethodPost, "/contributions/"+first+"/voids", `{"reasonCode":"duplicate","note":"Sent twice"}`, http.StatusOK, `"status":"voided"`)

	var page struct {
		TotalWaiting int               `json:"totalWaiting"`
		Items        []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal([]byte(send(http.MethodGet, "/review-queue", "", http.StatusOK)), &page); err != nil {
		t.Fatal(err)
	}
	if page.TotalWaiting != 0 || len(page.Items) != 0 {
		t.Errorf("queue not empty: %+v", page)
	}
}
