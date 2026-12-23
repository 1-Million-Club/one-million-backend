// Package identity handles member sign-in: OTP codes, the claim step,
// sessions and tokens. See docs/database-design (DB-9, DB-10, DB-36).
package identity

import (
	"context"
	"crypto/hmac"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nyaruka/phonenumbers"

	"github.com/1-Million-Club/one-million-backend/internal/platform/httpx"
)

// Limits and lifetimes from DB-9, DB-10 and DB-36.
const (
	CodeTTL          = 5 * time.Minute
	ResendAfter      = 60 * time.Second
	MaxAttempts      = 5
	AccessTTL        = 15 * time.Minute
	SessionTTL       = 5 * 24 * time.Hour
	ClaimTTL         = 15 * time.Minute
	perPhoneWindow   = 15 * time.Minute
	perPhoneMax      = 3
	perPhoneDailyMax = 10
	perIPWindow      = time.Hour
	perIPMax         = 20
)

// Errors returned to clients. Codes match api/app.yaml.
var (
	ErrMemberNotFound = httpx.NewError(http.StatusNotFound, "member_not_found", "This number isn't on the member list")
	ErrCodeInvalid    = httpx.NewError(http.StatusUnprocessableEntity, "code_invalid", "That code is wrong")
	ErrCodeExpired    = httpx.NewError(http.StatusUnprocessableEntity, "code_expired", "That code has expired; ask for a new one")
	ErrTooManyTries   = httpx.NewError(http.StatusUnprocessableEntity, "too_many_attempts", "Too many wrong codes; ask for a new one")
	ErrUnauthorized   = httpx.NewError(http.StatusUnauthorized, "unauthorized", "Sign in again")
	ErrSessionExpired = httpx.NewError(http.StatusUnauthorized, "session_expired", "Your session ended; sign in again")
	ErrSendFailed     = httpx.NewError(http.StatusBadGateway, "otp_send_failed", "We couldn't send the code; try again shortly")
)

// rateLimited is a 429 that tells the app how long to wait.
func rateLimited(wait time.Duration) *httpx.Error {
	e := httpx.NewError(http.StatusTooManyRequests, "rate_limited", "Too many requests; wait a moment")
	e.RetryAfter = wait
	return e
}

// Service runs sign-in against the database.
type Service struct {
	db     *pgxpool.Pool
	send   Sender
	hash   hasher
	tokens signer
	now    func() time.Time
	log    *slog.Logger
}

// Options configures a Service.
type Options struct {
	DB          *pgxpool.Pool
	Sender      Sender
	TokenSecret []byte
	HashSecret  []byte
	Logger      *slog.Logger
	Now         func() time.Time // for tests; defaults to time.Now
}

// NewService builds a Service.
func NewService(o Options) *Service {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return &Service{
		db: o.DB, send: o.Sender, hash: hasher{o.HashSecret}, tokens: signer{o.TokenSecret},
		now: o.Now, log: o.Logger,
	}
}

// NormalizePhone validates an E.164 number from the app.
func NormalizePhone(raw string) (string, bool) {
	num, err := phonenumbers.Parse(raw, "")
	if err != nil || !phonenumbers.IsValidNumber(num) {
		return "", false
	}
	return phonenumbers.Format(num, phonenumbers.E164), true
}

// OTPSent describes a code that went out.
type OTPSent struct {
	Channel     Channel
	ExpiresIn   time.Duration
	ResendAfter time.Duration
}

// RequestOTP sends a code to a member's phone. Unknown numbers get
// ErrMemberNotFound and no message. Every request counts toward the limits.
func (s *Service) RequestOTP(ctx context.Context, rawPhone, ip string) (OTPSent, error) {
	phone, ok := NormalizePhone(rawPhone)
	if !ok {
		return OTPSent{}, httpx.Validation("Not a valid phone number", httpx.FieldError{Field: "phone", Code: "bad_format"})
	}
	now := s.now()
	ipHash := s.hash.ipHash(ip)

	var (
		memberID string
		code     string
		chID     int64
		channel  = channelFor(phone)
	)
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// One request per phone at a time, so two taps can't both pass the limits.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, phone); err != nil {
			return err
		}
		if err := s.checkLimits(ctx, tx, phone, ipHash, now); err != nil {
			return err
		}

		var erased bool
		err := tx.QueryRow(ctx, `SELECT id, erased_at IS NOT NULL FROM member WHERE phone = $1`, phone).Scan(&memberID, &erased)
		found := err == nil && !erased
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}

		var ch *string
		if found {
			c := string(channel)
			ch = &c
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO otp_request (phone, found, ip_hash, channel, requested_at) VALUES ($1, $2, $3, $4, $5)`,
			phone, found, ipHash, ch, now); err != nil {
			return err
		}
		if !found {
			return nil
		}

		if code, err = newCode(); err != nil {
			return err
		}
		return tx.QueryRow(ctx,
			`INSERT INTO otp_challenge (member_id, phone, channel, code_hash, created_at, expires_at)
			 VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
			memberID, phone, string(channel), s.hash.codeHash(phone, code), now, now.Add(CodeTTL)).Scan(&chID)
	})
	if err != nil {
		return OTPSent{}, err
	}
	if code == "" {
		return OTPSent{}, ErrMemberNotFound
	}

	// Sent after commit: no outside calls inside a transaction.
	providerID, err := s.send.Send(ctx, Message{Phone: phone, Channel: channel, Code: code})
	if err != nil {
		s.log.ErrorContext(ctx, "sending OTP failed", "channel", channel, "error", err)
		return OTPSent{}, ErrSendFailed
	}
	if providerID != "" {
		if _, err := s.db.Exec(ctx, `UPDATE otp_challenge SET provider_message_id = $2 WHERE id = $1`, chID, providerID); err != nil {
			s.log.WarnContext(ctx, "saving provider message id failed", "error", err)
		}
	}
	return OTPSent{Channel: channel, ExpiresIn: CodeTTL, ResendAfter: ResendAfter}, nil
}

func (s *Service) checkLimits(ctx context.Context, tx pgx.Tx, phone string, ipHash []byte, now time.Time) error {
	var ipCount int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM otp_request WHERE ip_hash = $1 AND requested_at > $2`,
		ipHash, now.Add(-perIPWindow)).Scan(&ipCount); err != nil {
		return err
	}
	if ipCount >= perIPMax {
		return rateLimited(perIPWindow)
	}

	var inWindow, today int
	var last *time.Time
	if err := tx.QueryRow(ctx,
		`SELECT count(*) FILTER (WHERE requested_at > $2), count(*), max(requested_at)
		 FROM otp_request WHERE phone = $1 AND requested_at > $3`,
		phone, now.Add(-perPhoneWindow), now.Add(-24*time.Hour)).Scan(&inWindow, &today, &last); err != nil {
		return err
	}
	if last != nil && now.Sub(*last) < ResendAfter {
		return rateLimited(ResendAfter - now.Sub(*last))
	}
	if inWindow >= perPhoneMax {
		return rateLimited(perPhoneWindow)
	}
	if today >= perPhoneDailyMax {
		return rateLimited(24 * time.Hour)
	}
	return nil
}

// Tokens is a signed-in session.
type Tokens struct {
	AccessToken      string
	AccessExpiresAt  time.Time
	RefreshToken     string
	SessionExpiresAt time.Time
}

// Verified is the result of a correct code: a session for a claimed member,
// or a claim token for a first sign-in.
type Verified struct {
	Session        *Tokens
	ClaimToken     string
	ClaimExpiresAt time.Time
}

// VerifyOTP checks a code against the newest open one for the phone.
func (s *Service) VerifyOTP(ctx context.Context, rawPhone, code, deviceLabel string) (Verified, error) {
	phone, ok := NormalizePhone(rawPhone)
	if !ok {
		return Verified{}, ErrCodeInvalid
	}
	now := s.now()
	var out Verified
	var wrong error

	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var (
			id       int64
			memberID string
			hash     []byte
			attempts int
		)
		err := tx.QueryRow(ctx,
			`SELECT id, member_id, code_hash, attempts FROM otp_challenge
			 WHERE phone = $1 AND consumed_at IS NULL AND created_at > $2 AND expires_at > $3
			 ORDER BY created_at DESC LIMIT 1 FOR UPDATE`,
			phone, now.Add(-CodeTTL), now).Scan(&id, &memberID, &hash, &attempts)
		if errors.Is(err, pgx.ErrNoRows) {
			wrong = ErrCodeExpired
			return nil
		}
		if err != nil {
			return err
		}
		if attempts >= MaxAttempts {
			wrong = ErrTooManyTries
			return nil
		}
		if !hmac.Equal(hash, s.hash.codeHash(phone, code)) {
			if _, err := tx.Exec(ctx, `UPDATE otp_challenge SET attempts = attempts + 1 WHERE id = $1`, id); err != nil {
				return err
			}
			wrong = ErrCodeInvalid
			if attempts+1 >= MaxAttempts {
				wrong = ErrTooManyTries
			}
			return nil // commit the attempt
		}
		if _, err := tx.Exec(ctx, `UPDATE otp_challenge SET consumed_at = $2 WHERE id = $1`, id, now); err != nil {
			return err
		}

		var claimed, erased bool
		if err := tx.QueryRow(ctx, `SELECT claimed_at IS NOT NULL, erased_at IS NOT NULL FROM member WHERE id = $1`,
			memberID).Scan(&claimed, &erased); err != nil {
			return err
		}
		if erased {
			wrong = ErrCodeInvalid
			return nil
		}
		if claimed {
			t, err := s.startSession(ctx, tx, memberID, deviceLabel, now)
			out.Session = &t
			return err
		}
		out.ClaimToken, out.ClaimExpiresAt, err = s.startClaim(ctx, tx, memberID, now)
		return err
	})
	if err != nil {
		return Verified{}, err
	}
	if wrong != nil {
		return Verified{}, wrong
	}
	return out, nil
}

func (s *Service) startSession(ctx context.Context, tx pgx.Tx, memberID, deviceLabel string, now time.Time) (Tokens, error) {
	expires := now.Add(SessionTTL)
	var label *string
	if deviceLabel != "" {
		label = &deviceLabel
	}
	var sid int64
	if err := tx.QueryRow(ctx,
		`INSERT INTO member_session (member_id, kind, device_label, created_at, expires_at, last_used_at)
		 VALUES ($1, 'member', $2, $3, $4, $3) RETURNING id`,
		memberID, label, now, expires).Scan(&sid); err != nil {
		return Tokens{}, err
	}
	refresh, hash, err := newRefreshToken()
	if err != nil {
		return Tokens{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO refresh_token (session_id, token_hash, created_at) VALUES ($1, $2, $3)`,
		sid, hash, now); err != nil {
		return Tokens{}, err
	}
	return s.issue(Principal{MemberID: memberID, SessionID: sid, Kind: KindMember}, refresh, expires, now)
}

func (s *Service) issue(p Principal, refresh string, sessionExpires, now time.Time) (Tokens, error) {
	accessExp := now.Add(AccessTTL)
	if accessExp.After(sessionExpires) {
		accessExp = sessionExpires
	}
	access, err := s.tokens.sign(p, now, accessExp)
	if err != nil {
		return Tokens{}, err
	}
	return Tokens{AccessToken: access, AccessExpiresAt: accessExp, RefreshToken: refresh, SessionExpiresAt: sessionExpires}, nil
}

func (s *Service) startClaim(ctx context.Context, tx pgx.Tx, memberID string, now time.Time) (string, time.Time, error) {
	expires := now.Add(ClaimTTL)
	var sid int64
	if err := tx.QueryRow(ctx,
		`INSERT INTO member_session (member_id, kind, created_at, expires_at) VALUES ($1, 'claim', $2, $3) RETURNING id`,
		memberID, now, expires).Scan(&sid); err != nil {
		return "", time.Time{}, err
	}
	tok, err := s.tokens.sign(Principal{MemberID: memberID, SessionID: sid, Kind: KindClaim}, now, expires)
	return tok, expires, err
}

// Refresh swaps a refresh token for a new pair. Reusing an old token ends
// the session, since it means the token was copied.
func (s *Service) Refresh(ctx context.Context, refresh string) (Tokens, error) {
	now := s.now()
	var out Tokens
	var fail error
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var (
			tokID, sid      int64
			used            bool
			memberID, kind  string
			expires         time.Time
			revoked, erased bool
		)
		err := tx.QueryRow(ctx,
			`SELECT rt.id, rt.used_at IS NOT NULL, s.id, s.member_id, s.kind, s.expires_at, s.revoked_at IS NOT NULL,
			        m.erased_at IS NOT NULL
			 FROM refresh_token rt
			 JOIN member_session s ON s.id = rt.session_id
			 JOIN member m ON m.id = s.member_id
			 WHERE rt.token_hash = $1
			 FOR UPDATE OF rt, s`,
			refreshHash(refresh)).Scan(&tokID, &used, &sid, &memberID, &kind, &expires, &revoked, &erased)
		if errors.Is(err, pgx.ErrNoRows) {
			fail = ErrUnauthorized
			return nil
		}
		if err != nil {
			return err
		}
		switch {
		case revoked || erased || kind != KindMember:
			fail = ErrUnauthorized
			return nil
		case used:
			if _, err := tx.Exec(ctx,
				`UPDATE member_session SET revoked_at = $2, revoke_reason = 'token_reuse' WHERE id = $1`, sid, now); err != nil {
				return err
			}
			s.log.WarnContext(ctx, "refresh token reused; session revoked", "sessionId", sid)
			fail = ErrUnauthorized
			return nil
		case !now.Before(expires):
			fail = ErrSessionExpired
			return nil
		}

		next, hash, err := newRefreshToken()
		if err != nil {
			return err
		}
		var nextID int64
		if err := tx.QueryRow(ctx,
			`INSERT INTO refresh_token (session_id, token_hash, created_at) VALUES ($1, $2, $3) RETURNING id`,
			sid, hash, now).Scan(&nextID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE refresh_token SET used_at = $2, replaced_by = $3 WHERE id = $1`,
			tokID, now, nextID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE member_session SET last_used_at = $2 WHERE id = $1`, sid, now); err != nil {
			return err
		}
		out, err = s.issue(Principal{MemberID: memberID, SessionID: sid, Kind: KindMember}, next, expires, now)
		return err
	})
	if err != nil {
		return Tokens{}, err
	}
	if fail != nil {
		return Tokens{}, fail
	}
	return out, nil
}

// Logout ends a session. Ending one that's already ended is fine.
func (s *Service) Logout(ctx context.Context, p Principal) error {
	_, err := s.db.Exec(ctx,
		`UPDATE member_session SET revoked_at = $3, revoke_reason = 'logout'
		 WHERE id = $1 AND member_id = $2 AND revoked_at IS NULL`, p.SessionID, p.MemberID, s.now())
	return err
}

// Authenticate turns a bearer token into a Principal of the wanted kind.
// Member tokens are checked by signature alone (DB-10); claim tokens are
// checked against their session too, by the claim methods.
func (s *Service) Authenticate(raw, wantKind string) (Principal, error) {
	p, err := s.tokens.parse(raw, s.now())
	if err != nil || p.Kind != wantKind {
		return Principal{}, ErrUnauthorized
	}
	return p, nil
}

// ClaimInfo is shown on the "Confirm membership" screen.
type ClaimInfo struct {
	Name        string
	CohortYear  int
	IntakeLabel string
}

// openClaim locks a live, unclaimed claim session.
func (s *Service) openClaim(ctx context.Context, tx pgx.Tx, p Principal, now time.Time) error {
	var revoked, claimed bool
	var expires time.Time
	err := tx.QueryRow(ctx,
		`SELECT s.revoked_at IS NOT NULL, s.expires_at, m.claimed_at IS NOT NULL
		 FROM member_session s JOIN member m ON m.id = s.member_id
		 WHERE s.id = $1 AND s.member_id = $2 AND s.kind = 'claim'
		 FOR UPDATE OF s`, p.SessionID, p.MemberID).Scan(&revoked, &expires, &claimed)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUnauthorized
	}
	if err != nil {
		return err
	}
	if revoked || claimed || !now.Before(expires) {
		return ErrUnauthorized
	}
	return nil
}

// GetClaim returns the membership waiting to be confirmed.
func (s *Service) GetClaim(ctx context.Context, p Principal) (ClaimInfo, error) {
	var info ClaimInfo
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := s.openClaim(ctx, tx, p, s.now()); err != nil {
			return err
		}
		var label *string
		if err := tx.QueryRow(ctx, `SELECT name, intake_year, intake_label FROM member WHERE id = $1`, p.MemberID).
			Scan(&info.Name, &info.CohortYear, &label); err != nil {
			return err
		}
		if label != nil {
			info.IntakeLabel = *label
		}
		return nil
	})
	return info, err
}

// ConfirmClaim claims the account and starts a member session.
func (s *Service) ConfirmClaim(ctx context.Context, p Principal, deviceLabel string) (Tokens, error) {
	now := s.now()
	var out Tokens
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := s.openClaim(ctx, tx, p, now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE member SET claimed_at = $2 WHERE id = $1 AND claimed_at IS NULL`, p.MemberID, now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`UPDATE member_session SET revoked_at = $2, revoke_reason = 'claim_confirmed' WHERE id = $1`, p.SessionID, now); err != nil {
			return err
		}
		var err error
		out, err = s.startSession(ctx, tx, p.MemberID, deviceLabel, now)
		return err
	})
	return out, err
}

// DisputeClaim ends the claim, leaves the account unclaimed and flags it.
func (s *Service) DisputeClaim(ctx context.Context, p Principal) error {
	now := s.now()
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := s.openClaim(ctx, tx, p, now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`UPDATE member_session SET revoked_at = $2, revoke_reason = 'claim_disputed' WHERE id = $1`, p.SessionID, now); err != nil {
			return err
		}
		_, err := tx.Exec(ctx,
			`INSERT INTO audit_event (action, actor_kind, by_member_id, subject_kind, subject_id, member_id, request_id)
			 VALUES ('member.claim_disputed', 'member', $1::uuid, 'member', $1::text, $1::uuid, $2)`,
			p.MemberID, httpx.RequestID(ctx))
		if err != nil {
			return fmt.Errorf("recording dispute: %w", err)
		}
		return nil
	})
}
