package identity_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1-Million-Club/one-million-backend/internal/identity"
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

type harness struct {
	svc    *identity.Service
	pool   *pgxpool.Pool
	sender *identity.FakeSender
	clock  *clock
}

func setup(t *testing.T) harness {
	t.Helper()
	pool := testdb.New(t)
	h := harness{
		pool:   pool,
		sender: &identity.FakeSender{},
		clock:  &clock{now: time.Date(2027, 1, 10, 9, 0, 0, 0, time.UTC)},
	}
	h.svc = identity.NewService(identity.Options{
		DB:          pool,
		Sender:      h.sender,
		TokenSecret: []byte(strings.Repeat("t", 32)),
		HashSecret:  []byte(strings.Repeat("h", 32)),
		Now:         h.clock.Now,
	})
	return h
}

var seq int

// member inserts a fake member and returns its id and phone.
func (h harness) member(t *testing.T, claimed bool) (id, phone string) {
	t.Helper()
	seq++
	phone = fmt.Sprintf("+23324%07d", seq)
	var claimedAt any
	if claimed {
		claimedAt = h.clock.Now().Add(-24 * time.Hour)
	}
	if err := h.pool.QueryRow(context.Background(),
		`INSERT INTO member (name, phone, username, intake_year, intake_label, claimed_at)
		 VALUES ('Test Member', $1, $2, 2026, 'Cohort 1', $3) RETURNING id`,
		phone, fmt.Sprintf("Steady Kente %d", seq), claimedAt).Scan(&id); err != nil {
		t.Fatalf("inserting member: %v", err)
	}
	return id, phone
}

// ip gives each test its own address so the per-IP limit doesn't leak between them.
func ip(t *testing.T) string { return "test-ip/" + t.Name() }

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var e *httpx.Error
	if !errors.As(err, &e) || e.Code != code {
		t.Fatalf("got error %v, want code %s", err, code)
	}
}

func (h harness) signIn(t *testing.T, phone string) identity.Verified {
	t.Helper()
	if _, err := h.svc.RequestOTP(t.Context(), phone, ip(t)); err != nil {
		t.Fatalf("RequestOTP: %v", err)
	}
	v, err := h.svc.VerifyOTP(t.Context(), phone, h.sender.Last().Code, "Test phone")
	if err != nil {
		t.Fatalf("VerifyOTP: %v", err)
	}
	return v
}

func count(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRequestOTP(t *testing.T) {
	h := setup(t)

	t.Run("a Ghana number gets an SMS and the code is stored hashed", func(t *testing.T) {
		_, phone := h.member(t, true)
		sent, err := h.svc.RequestOTP(t.Context(), phone, ip(t))
		if err != nil {
			t.Fatal(err)
		}
		if sent.Channel != identity.ChannelSMS || h.sender.Last().Channel != identity.ChannelSMS {
			t.Errorf("channel = %s, want sms", sent.Channel)
		}
		code := h.sender.Last().Code
		if len(code) != 6 {
			t.Errorf("code %q is not 6 digits", code)
		}
		if n := count(t, h.pool, `SELECT count(*) FROM otp_challenge WHERE phone = $1 AND position($2::bytea in code_hash) > 0`,
			phone, []byte(code)); n != 0 {
			t.Error("the plain code is in the database")
		}
		if n := count(t, h.pool, `SELECT count(*) FROM otp_challenge WHERE phone = $1 AND provider_message_id IS NOT NULL`, phone); n != 1 {
			t.Error("provider message id not saved")
		}
	})

	t.Run("an unknown number is logged, not sent", func(t *testing.T) {
		before := len(h.sender.Sent)
		_, err := h.svc.RequestOTP(t.Context(), "+233209999999", ip(t))
		wantCode(t, err, "member_not_found")
		if len(h.sender.Sent) != before {
			t.Error("a code was sent to an unknown number")
		}
		if n := count(t, h.pool, `SELECT count(*) FROM otp_request WHERE phone = '+233209999999' AND NOT found`); n != 1 {
			t.Errorf("otp_request rows = %d, want 1", n)
		}
	})

	t.Run("a bad number is a validation error", func(t *testing.T) {
		_, err := h.svc.RequestOTP(t.Context(), "12345", ip(t))
		wantCode(t, err, "validation_failed")
	})

	t.Run("resend waits 60 seconds, then 3 per 15 minutes", func(t *testing.T) {
		_, phone := h.member(t, true)
		if _, err := h.svc.RequestOTP(t.Context(), phone, ip(t)); err != nil {
			t.Fatal(err)
		}
		_, err := h.svc.RequestOTP(t.Context(), phone, ip(t))
		wantCode(t, err, "rate_limited")
		var e *httpx.Error
		errors.As(err, &e)
		if e.RetryAfter <= 0 || e.RetryAfter > identity.ResendAfter {
			t.Errorf("RetryAfter = %v", e.RetryAfter)
		}
		for range 2 {
			h.clock.Add(61 * time.Second)
			if _, err := h.svc.RequestOTP(t.Context(), phone, ip(t)); err != nil {
				t.Fatal(err)
			}
		}
		h.clock.Add(61 * time.Second)
		_, err = h.svc.RequestOTP(t.Context(), phone, ip(t))
		wantCode(t, err, "rate_limited")
	})

	t.Run("20 requests per IP per hour", func(t *testing.T) {
		addr := ip(t)
		for i := range 20 {
			_, err := h.svc.RequestOTP(t.Context(), fmt.Sprintf("+23320%07d", 5000000+i), addr)
			wantCode(t, err, "member_not_found")
		}
		_, err := h.svc.RequestOTP(t.Context(), "+233205999999", addr)
		wantCode(t, err, "rate_limited")
	})

	t.Run("a send failure is reported, not hidden", func(t *testing.T) {
		_, phone := h.member(t, true)
		h.sender.Err = errors.New("zend down")
		defer func() { h.sender.Err = nil }()
		_, err := h.svc.RequestOTP(t.Context(), phone, ip(t))
		wantCode(t, err, "otp_send_failed")
	})
}

func TestVerifyOTP(t *testing.T) {
	h := setup(t)

	t.Run("a claimed member gets a session", func(t *testing.T) {
		id, phone := h.member(t, true)
		v := h.signIn(t, phone)
		if v.Session == nil || v.ClaimToken != "" {
			t.Fatalf("got %+v, want a session", v)
		}
		p, err := h.svc.Authenticate(v.Session.AccessToken, identity.KindMember)
		if err != nil || p.MemberID != id {
			t.Fatalf("Authenticate: %+v %v", p, err)
		}
		if got := v.Session.SessionExpiresAt.Sub(h.clock.Now()); got != identity.SessionTTL {
			t.Errorf("session lasts %v, want 5 days", got)
		}
	})

	t.Run("an unclaimed member gets a claim token that can't act as a member", func(t *testing.T) {
		_, phone := h.member(t, false)
		v := h.signIn(t, phone)
		if v.Session != nil || v.ClaimToken == "" {
			t.Fatalf("got %+v, want a claim token", v)
		}
		if _, err := h.svc.Authenticate(v.ClaimToken, identity.KindMember); err == nil {
			t.Error("a claim token was accepted as a member token")
		}
	})

	t.Run("a code works once", func(t *testing.T) {
		_, phone := h.member(t, true)
		if _, err := h.svc.RequestOTP(t.Context(), phone, ip(t)); err != nil {
			t.Fatal(err)
		}
		code := h.sender.Last().Code
		if _, err := h.svc.VerifyOTP(t.Context(), phone, code, ""); err != nil {
			t.Fatal(err)
		}
		_, err := h.svc.VerifyOTP(t.Context(), phone, code, "")
		wantCode(t, err, "code_expired")
	})

	t.Run("five wrong codes lock it, even with the right one after", func(t *testing.T) {
		_, phone := h.member(t, true)
		if _, err := h.svc.RequestOTP(t.Context(), phone, ip(t)); err != nil {
			t.Fatal(err)
		}
		right := h.sender.Last().Code
		wrong := "000000"
		if right == wrong {
			wrong = "111111"
		}
		for i := 1; i <= 4; i++ {
			_, err := h.svc.VerifyOTP(t.Context(), phone, wrong, "")
			wantCode(t, err, "code_invalid")
		}
		_, err := h.svc.VerifyOTP(t.Context(), phone, wrong, "")
		wantCode(t, err, "too_many_attempts")
		_, err = h.svc.VerifyOTP(t.Context(), phone, right, "")
		wantCode(t, err, "too_many_attempts")
	})

	t.Run("a code expires after 5 minutes", func(t *testing.T) {
		_, phone := h.member(t, true)
		if _, err := h.svc.RequestOTP(t.Context(), phone, ip(t)); err != nil {
			t.Fatal(err)
		}
		h.clock.Add(identity.CodeTTL + time.Second)
		_, err := h.svc.VerifyOTP(t.Context(), phone, h.sender.Last().Code, "")
		wantCode(t, err, "code_expired")
	})

	t.Run("only the newest code counts", func(t *testing.T) {
		_, phone := h.member(t, true)
		if _, err := h.svc.RequestOTP(t.Context(), phone, ip(t)); err != nil {
			t.Fatal(err)
		}
		first := h.sender.Last().Code
		h.clock.Add(61 * time.Second)
		if _, err := h.svc.RequestOTP(t.Context(), phone, ip(t)); err != nil {
			t.Fatal(err)
		}
		if first == h.sender.Last().Code {
			t.Skip("both codes happened to match")
		}
		_, err := h.svc.VerifyOTP(t.Context(), phone, first, "")
		wantCode(t, err, "code_invalid")
	})
}

func TestRefreshAndLogout(t *testing.T) {
	h := setup(t)

	t.Run("refresh rotates the token but not the session expiry", func(t *testing.T) {
		_, phone := h.member(t, true)
		s := h.signIn(t, phone).Session
		h.clock.Add(time.Hour)
		next, err := h.svc.Refresh(t.Context(), s.RefreshToken)
		if err != nil {
			t.Fatal(err)
		}
		if next.RefreshToken == s.RefreshToken || !next.SessionExpiresAt.Equal(s.SessionExpiresAt) {
			t.Errorf("got %+v", next)
		}
	})

	t.Run("reusing an old refresh token ends the session", func(t *testing.T) {
		_, phone := h.member(t, true)
		s := h.signIn(t, phone).Session
		next, err := h.svc.Refresh(t.Context(), s.RefreshToken)
		if err != nil {
			t.Fatal(err)
		}
		_, err = h.svc.Refresh(t.Context(), s.RefreshToken)
		wantCode(t, err, "unauthorized")
		_, err = h.svc.Refresh(t.Context(), next.RefreshToken)
		wantCode(t, err, "unauthorized")
		if n := count(t, h.pool, `SELECT count(*) FROM member_session WHERE revoke_reason = 'token_reuse'`); n != 1 {
			t.Errorf("token_reuse sessions = %d, want 1", n)
		}
	})

	t.Run("after 5 days the member signs in again", func(t *testing.T) {
		_, phone := h.member(t, true)
		s := h.signIn(t, phone).Session
		h.clock.Add(identity.SessionTTL)
		_, err := h.svc.Refresh(t.Context(), s.RefreshToken)
		wantCode(t, err, "session_expired")
	})

	t.Run("the last access token stops at the session's end", func(t *testing.T) {
		_, phone := h.member(t, true)
		s := h.signIn(t, phone).Session
		h.clock.Add(identity.SessionTTL - 5*time.Minute)
		next, err := h.svc.Refresh(t.Context(), s.RefreshToken)
		if err != nil {
			t.Fatal(err)
		}
		if !next.AccessExpiresAt.Equal(s.SessionExpiresAt) {
			t.Errorf("access expires %v, session %v", next.AccessExpiresAt, s.SessionExpiresAt)
		}
	})

	t.Run("logout stops refresh", func(t *testing.T) {
		_, phone := h.member(t, true)
		s := h.signIn(t, phone).Session
		p, err := h.svc.Authenticate(s.AccessToken, identity.KindMember)
		if err != nil {
			t.Fatal(err)
		}
		if err := h.svc.Logout(t.Context(), p); err != nil {
			t.Fatal(err)
		}
		_, err = h.svc.Refresh(t.Context(), s.RefreshToken)
		wantCode(t, err, "unauthorized")
	})

	t.Run("an access token expires after 15 minutes", func(t *testing.T) {
		_, phone := h.member(t, true)
		s := h.signIn(t, phone).Session
		h.clock.Add(identity.AccessTTL + time.Second)
		if _, err := h.svc.Authenticate(s.AccessToken, identity.KindMember); err == nil {
			t.Error("an expired access token was accepted")
		}
	})

	t.Run("a token signed with another key is refused", func(t *testing.T) {
		_, phone := h.member(t, true)
		s := h.signIn(t, phone).Session
		other := identity.NewService(identity.Options{
			DB: h.pool, Sender: h.sender, Now: h.clock.Now,
			TokenSecret: []byte(strings.Repeat("x", 32)), HashSecret: []byte(strings.Repeat("h", 32)),
		})
		if _, err := other.Authenticate(s.AccessToken, identity.KindMember); err == nil {
			t.Error("a token from another key was accepted")
		}
	})
}

func TestClaim(t *testing.T) {
	h := setup(t)

	claimToken := func(t *testing.T) identity.Principal {
		t.Helper()
		_, phone := h.member(t, false)
		v := h.signIn(t, phone)
		p, err := h.svc.Authenticate(v.ClaimToken, identity.KindClaim)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}

	t.Run("shows the membership", func(t *testing.T) {
		p := claimToken(t)
		info, err := h.svc.GetClaim(t.Context(), p)
		if err != nil {
			t.Fatal(err)
		}
		if info.Name != "Test Member" || info.CohortYear != 2026 || info.IntakeLabel != "Cohort 1" {
			t.Errorf("got %+v", info)
		}
	})

	t.Run("confirming claims the account, once", func(t *testing.T) {
		p := claimToken(t)
		s, err := h.svc.ConfirmClaim(t.Context(), p, "Test phone")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.svc.Authenticate(s.AccessToken, identity.KindMember); err != nil {
			t.Fatal(err)
		}
		if n := count(t, h.pool, `SELECT count(*) FROM member WHERE id = $1 AND claimed_at IS NOT NULL`, p.MemberID); n != 1 {
			t.Error("member not claimed")
		}
		_, err = h.svc.ConfirmClaim(t.Context(), p, "")
		wantCode(t, err, "unauthorized")
	})

	t.Run("disputing leaves it unclaimed and flags it", func(t *testing.T) {
		p := claimToken(t)
		if err := h.svc.DisputeClaim(t.Context(), p); err != nil {
			t.Fatal(err)
		}
		if n := count(t, h.pool, `SELECT count(*) FROM member WHERE id = $1 AND claimed_at IS NULL`, p.MemberID); n != 1 {
			t.Error("member was claimed")
		}
		if n := count(t, h.pool, `SELECT count(*) FROM audit_event WHERE action = 'member.claim_disputed' AND member_id = $1`, p.MemberID); n != 1 {
			t.Error("no dispute recorded")
		}
		_, err := h.svc.ConfirmClaim(t.Context(), p, "")
		wantCode(t, err, "unauthorized")
	})

	t.Run("a claim token expires after 15 minutes", func(t *testing.T) {
		p := claimToken(t)
		h.clock.Add(identity.ClaimTTL)
		_, err := h.svc.GetClaim(t.Context(), p)
		wantCode(t, err, "unauthorized")
	})

	t.Run("an already claimed member just signs in", func(t *testing.T) {
		_, phone := h.member(t, true)
		if v := h.signIn(t, phone); v.Session == nil {
			t.Error("a claimed member was asked to claim again")
		}
	})
}
