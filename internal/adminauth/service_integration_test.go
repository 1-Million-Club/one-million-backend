package adminauth_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/1-Million-Club/one-million-backend/internal/adminauth"
	"github.com/1-Million-Club/one-million-backend/internal/platform/httpx"
	"github.com/1-Million-Club/one-million-backend/internal/testdb"
)

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

var desk = adminauth.Client{IP: "198.51.100.7", UserAgent: "Mozilla/5.0 Test Browser"}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var e *httpx.Error
	if !errors.As(err, &e) || e.Code != code {
		t.Fatalf("got error %v, want code %s", err, code)
	}
}

func TestAdminSignIn(t *testing.T) {
	pool := testdb.New(t)
	clk := &clock{now: time.Date(2027, 1, 10, 9, 0, 0, 0, time.UTC)}
	google := adminauth.FakeVerifier{
		"tok-ama":        {Sub: "google-ama", Email: "Ama.Reviewer@example.com", EmailVerified: true},
		"tok-ama-new":    {Sub: "google-ama", Email: "ama.renamed@example.com", EmailVerified: true},
		"tok-impostor":   {Sub: "google-other", Email: "ama.reviewer@example.com", EmailVerified: true},
		"tok-stranger":   {Sub: "google-stranger", Email: "stranger@example.com", EmailVerified: true},
		"tok-unverified": {Sub: "google-kofi", Email: "kofi@example.com", EmailVerified: false},
		"tok-kofi":       {Sub: "google-kofi", Email: "kofi@example.com", EmailVerified: true},
	}
	svc := adminauth.NewService(adminauth.Options{
		DB: pool, Google: google, HashSecret: []byte(strings.Repeat("h", 32)), Now: clk.Now,
	})
	ctx := context.Background()
	for _, r := range [][2]string{{"ama.reviewer@example.com", "Ama Reviewer"}, {"kofi@example.com", "Kofi Reviewer"}} {
		if err := adminauth.AddReviewer(ctx, pool, r[0], r[1]); err != nil {
			t.Fatal(err)
		}
	}

	signIn := func(t *testing.T, idToken string) string {
		t.Helper()
		cookie, _, err := svc.SignIn(t.Context(), idToken, desk)
		if err != nil {
			t.Fatalf("SignIn(%s): %v", idToken, err)
		}
		return cookie
	}

	t.Run("adding the same email twice is refused", func(t *testing.T) {
		if err := adminauth.AddReviewer(ctx, pool, "AMA.reviewer@example.com", "Again"); !errors.Is(err, adminauth.ErrAlreadyReviewer) {
			t.Errorf("got %v", err)
		}
	})

	t.Run("an email not on the list is refused", func(t *testing.T) {
		_, _, err := svc.SignIn(t.Context(), "tok-stranger", desk)
		wantCode(t, err, "not_a_reviewer")
	})

	t.Run("a bad Google token is refused", func(t *testing.T) {
		_, _, err := svc.SignIn(t.Context(), "forged", desk)
		wantCode(t, err, "unauthorized")
	})

	t.Run("an unverified Google email is refused", func(t *testing.T) {
		_, _, err := svc.SignIn(t.Context(), "tok-unverified", desk)
		wantCode(t, err, "not_a_reviewer")
	})

	t.Run("first sign-in matches the email, case ignored, and links the account", func(t *testing.T) {
		cookie, a, err := svc.SignIn(t.Context(), "tok-ama", desk)
		if err != nil {
			t.Fatal(err)
		}
		if a.Name != "Ama Reviewer" || a.Role != "reviewer" {
			t.Errorf("got %+v", a)
		}
		if got, err := svc.Authenticate(t.Context(), cookie, desk); err != nil || got.ID != a.ID {
			t.Fatalf("Authenticate: %+v %v", got, err)
		}
	})

	t.Run("after linking, Google's id is what matches", func(t *testing.T) {
		// Same Google account with a changed email still gets in.
		signIn(t, "tok-ama-new")
		// Another Google account with the listed email does not.
		_, _, err := svc.SignIn(t.Context(), "tok-impostor", desk)
		wantCode(t, err, "not_a_reviewer")
	})

	t.Run("30 minutes idle ends the session", func(t *testing.T) {
		cookie := signIn(t, "tok-ama")
		clk.Add(adminauth.IdleTimeout)
		_, err := svc.Authenticate(t.Context(), cookie, desk)
		wantCode(t, err, "unauthorized")
	})

	t.Run("activity keeps it alive, but not past 8 hours", func(t *testing.T) {
		cookie := signIn(t, "tok-ama")
		for elapsed := time.Duration(0); elapsed < adminauth.SessionTTL-20*time.Minute; elapsed += 20 * time.Minute {
			clk.Add(20 * time.Minute)
			if _, err := svc.Authenticate(t.Context(), cookie, desk); err != nil {
				t.Fatalf("after %v: %v", elapsed+20*time.Minute, err)
			}
		}
		clk.Add(20 * time.Minute)
		_, err := svc.Authenticate(t.Context(), cookie, desk)
		wantCode(t, err, "unauthorized")
	})

	t.Run("a different IP or browser ends the session", func(t *testing.T) {
		cookie := signIn(t, "tok-ama")
		_, err := svc.Authenticate(t.Context(), cookie, adminauth.Client{IP: "203.0.113.9", UserAgent: desk.UserAgent})
		wantCode(t, err, "unauthorized")
		if _, err := svc.Authenticate(t.Context(), cookie, desk); err == nil {
			t.Error("the session survived an IP change")
		}

		cookie = signIn(t, "tok-ama")
		_, err = svc.Authenticate(t.Context(), cookie, adminauth.Client{IP: desk.IP, UserAgent: "curl/8.0"})
		wantCode(t, err, "unauthorized")
	})

	t.Run("sign out ends the session", func(t *testing.T) {
		cookie := signIn(t, "tok-ama")
		a, err := svc.Authenticate(t.Context(), cookie, desk)
		if err != nil {
			t.Fatal(err)
		}
		if err := svc.SignOut(t.Context(), a); err != nil {
			t.Fatal(err)
		}
		_, err = svc.Authenticate(t.Context(), cookie, desk)
		wantCode(t, err, "unauthorized")
	})

	t.Run("removing a reviewer locks them out on the next request", func(t *testing.T) {
		cookie := signIn(t, "tok-kofi")
		if _, err := svc.Authenticate(t.Context(), cookie, desk); err != nil {
			t.Fatal(err)
		}
		if err := adminauth.RemoveReviewer(ctx, pool, "KOFI@example.com"); err != nil {
			t.Fatal(err)
		}
		_, err := svc.Authenticate(t.Context(), cookie, desk)
		wantCode(t, err, "unauthorized")
		_, _, err = svc.SignIn(t.Context(), "tok-kofi", desk)
		wantCode(t, err, "not_a_reviewer")
		if err := adminauth.RemoveReviewer(ctx, pool, "kofi@example.com"); !errors.Is(err, adminauth.ErrNoSuchReviewer) {
			t.Errorf("second removal: %v", err)
		}
	})

	t.Run("the list and the audit trail", func(t *testing.T) {
		list, err := adminauth.ListReviewers(ctx, pool)
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != 2 || !list[0].Active || list[1].Active || !list[0].SignedInAt {
			t.Errorf("got %+v", list)
		}
		var added, removed int
		if err := pool.QueryRow(ctx,
			`SELECT count(*) FILTER (WHERE action = 'admin.added'), count(*) FILTER (WHERE action = 'admin.deactivated') FROM audit_event`,
		).Scan(&added, &removed); err != nil {
			t.Fatal(err)
		}
		if added != 2 || removed != 1 {
			t.Errorf("audit: %d added, %d removed", added, removed)
		}
	})
}
