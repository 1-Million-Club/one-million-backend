// Package adminauth signs reviewers in to the review web with Google and
// keeps their sessions (DB-12).
package adminauth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1-Million-Club/one-million-backend/internal/platform/httpx"
)

// Session limits from DB-12.
const (
	IdleTimeout  = 30 * time.Minute
	SessionTTL   = 8 * time.Hour
	touchEvery   = time.Minute // last_seen_at is written at most once a minute
	tokenEntropy = 32
)

// Errors returned to the review web. Codes match api/admin.yaml.
var (
	ErrUnauthorized = httpx.NewError(http.StatusUnauthorized, "unauthorized", "Sign in again")
	ErrNotReviewer  = httpx.NewError(http.StatusForbidden, "not_a_reviewer", "This Google account isn't on the reviewer list")
	ErrForbidden    = httpx.NewError(http.StatusForbidden, "forbidden", "This route is for reviewers")
)

// GoogleIdentity is what a verified Google ID token says about the person.
type GoogleIdentity struct {
	Sub           string
	Email         string
	EmailVerified bool
}

// Verifier checks a Google ID token.
type Verifier interface {
	Verify(ctx context.Context, idToken string) (GoogleIdentity, error)
}

// Admin is a signed-in reviewer.
type Admin struct {
	ID        string
	SessionID int64
	Email     string
	Name      string
	Role      string
}

// Client describes where a request came from, to tie a session to it.
type Client struct {
	IP        string
	UserAgent string
}

// Service runs reviewer sign-in against the database.
type Service struct {
	db      *pgxpool.Pool
	google  Verifier
	hashKey []byte
	now     func() time.Time
	log     *slog.Logger
}

// Options configures a Service.
type Options struct {
	DB         *pgxpool.Pool
	Google     Verifier
	HashSecret []byte
	Logger     *slog.Logger
	Now        func() time.Time
}

// NewService builds a Service.
func NewService(o Options) *Service {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return &Service{db: o.DB, google: o.Google, hashKey: o.HashSecret, now: o.Now, log: o.Logger}
}

func (s *Service) keyed(purpose, value string) []byte {
	m := hmac.New(sha256.New, s.hashKey)
	m.Write([]byte(purpose))
	m.Write([]byte{0})
	m.Write([]byte(value))
	return m.Sum(nil)
}

func tokenHash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// SignIn verifies a Google ID token, matches the reviewer list and starts a
// session. It returns the cookie value. A reviewer is matched by Google's
// stable id; the email is used only until that id is first recorded.
func (s *Service) SignIn(ctx context.Context, idToken string, c Client) (string, Admin, error) {
	g, err := s.google.Verify(ctx, idToken)
	if err != nil {
		s.log.InfoContext(ctx, "admin sign-in refused", "reason", "bad_token")
		return "", Admin{}, ErrUnauthorized
	}
	if !g.EmailVerified || g.Sub == "" {
		s.log.InfoContext(ctx, "admin sign-in refused", "reason", "email_not_verified")
		return "", Admin{}, ErrNotReviewer
	}

	now := s.now()
	var b [tokenEntropy]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", Admin{}, fmt.Errorf("generating session token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(b[:])

	var a Admin
	var refused bool
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var active bool
		var sub *string
		err := tx.QueryRow(ctx,
			`SELECT id, email, name, role, active, google_sub FROM admin_user WHERE google_sub = $1 FOR UPDATE`, g.Sub).
			Scan(&a.ID, &a.Email, &a.Name, &a.Role, &active, &sub)
		if errors.Is(err, pgx.ErrNoRows) {
			// First sign-in: match by email, but only a row no Google account has claimed.
			err = tx.QueryRow(ctx,
				`SELECT id, email, name, role, active, google_sub FROM admin_user
				 WHERE lower(email) = lower($1) AND google_sub IS NULL FOR UPDATE`, g.Email).
				Scan(&a.ID, &a.Email, &a.Name, &a.Role, &active, &sub)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			refused = true
			return nil
		}
		if err != nil {
			return err
		}
		if !active {
			refused = true
			return nil
		}
		if sub == nil {
			if _, err := tx.Exec(ctx, `UPDATE admin_user SET google_sub = $2 WHERE id = $1`, a.ID, g.Sub); err != nil {
				return err
			}
		}
		return tx.QueryRow(ctx,
			`INSERT INTO admin_session (admin_user_id, token_hash, ip_hash, user_agent_hash, created_at, expires_at, last_seen_at)
			 VALUES ($1, $2, $3, $4, $5, $6, $5) RETURNING id`,
			a.ID, tokenHash(token), s.keyed("ip", c.IP), s.keyed("ua", c.UserAgent), now, now.Add(SessionTTL)).Scan(&a.SessionID)
	})
	if err != nil {
		return "", Admin{}, err
	}
	if refused {
		s.log.InfoContext(ctx, "admin sign-in refused", "reason", "not_on_list")
		return "", Admin{}, ErrNotReviewer
	}
	s.log.InfoContext(ctx, "admin signed in", "adminId", a.ID)
	return token, a, nil
}

// Authenticate checks a session cookie on every request. It ends the session
// when the reviewer was removed, after 30 minutes idle, or when the IP or
// browser differs from sign-in. Past 8 hours the session is simply over.
func (s *Service) Authenticate(ctx context.Context, token string, c Client) (Admin, error) {
	now := s.now()
	var a Admin
	var fail error
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var (
			ipHash, uaHash    []byte
			expires, lastSeen time.Time
			revoked, active   bool
		)
		err := tx.QueryRow(ctx,
			`SELECT s.id, s.ip_hash, s.user_agent_hash, s.expires_at, s.last_seen_at, s.revoked_at IS NOT NULL,
			        u.id, u.email, u.name, u.role, u.active
			 FROM admin_session s JOIN admin_user u ON u.id = s.admin_user_id
			 WHERE s.token_hash = $1
			 FOR UPDATE OF s`, tokenHash(token)).
			Scan(&a.SessionID, &ipHash, &uaHash, &expires, &lastSeen, &revoked, &a.ID, &a.Email, &a.Name, &a.Role, &active)
		if errors.Is(err, pgx.ErrNoRows) {
			fail = ErrUnauthorized
			return nil
		}
		if err != nil {
			return err
		}
		if revoked || !now.Before(expires) {
			fail = ErrUnauthorized
			return nil
		}

		reason := ""
		switch {
		case !active:
			reason = "deactivated"
		case now.Sub(lastSeen) >= IdleTimeout:
			reason = "idle"
		case !hmac.Equal(ipHash, s.keyed("ip", c.IP)):
			reason = "ip_changed"
		case !hmac.Equal(uaHash, s.keyed("ua", c.UserAgent)):
			reason = "agent_changed"
		}
		if reason != "" {
			if _, err := tx.Exec(ctx,
				`UPDATE admin_session SET revoked_at = $2, revoke_reason = $3 WHERE id = $1`, a.SessionID, now, reason); err != nil {
				return err
			}
			s.log.InfoContext(ctx, "admin session ended", "adminId", a.ID, "reason", reason)
			fail = ErrUnauthorized
			return nil
		}
		if now.Sub(lastSeen) >= touchEvery {
			_, err = tx.Exec(ctx, `UPDATE admin_session SET last_seen_at = $2 WHERE id = $1`, a.SessionID, now)
		}
		return err
	})
	if err != nil {
		return Admin{}, err
	}
	if fail != nil {
		return Admin{}, fail
	}
	return a, nil
}

// SignOut ends a session. Ending one that's already ended is fine.
func (s *Service) SignOut(ctx context.Context, a Admin) error {
	_, err := s.db.Exec(ctx,
		`UPDATE admin_session SET revoked_at = $2, revoke_reason = 'sign_out'
		 WHERE id = $1 AND admin_user_id = $3 AND revoked_at IS NULL`, a.SessionID, s.now(), a.ID)
	return err
}
