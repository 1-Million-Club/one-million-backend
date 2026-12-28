// Package notify writes the member's inbox and pushes the same messages to
// their phones (DB-24, DB-37). A message and its River job are written in the
// transaction that caused them, so a rolled-back decision sends nothing.
package notify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/1-Million-Club/one-million-backend/internal/members"
	"github.com/1-Million-Club/one-million-backend/internal/platform/httpx"
)

// The message types.
const (
	TypeApproved = "contribution_approved"
	TypeRejected = "contribution_rejected"
	TypeNudge    = "monthly_nudge"
	TypeBoard    = "leaderboard_final"
)

// Queue is the River queue pushes run on, apart from the daily jobs.
const Queue = "push"

const maxAttempts = 5

// Why a message wasn't pushed. It's still in the inbox.
const (
	reasonSwitchedOff = "switched_off"
	reasonNoDevice    = "no_device"
	reasonPushOff     = "push_not_configured"
)

// ErrNotFound covers messages that don't exist or belong to someone else.
var ErrNotFound = httpx.NewError(http.StatusNotFound, "not_found", "We couldn't find that notification")

// SendArgs is the job that pushes one message. It carries only the id, so
// the job table holds nothing personal.
type SendArgs struct {
	NotificationID string `json:"notificationId"`
}

// Kind names the job.
func (SendArgs) Kind() string { return "push_send" }

// InsertOpts puts it on its own queue.
func (SendArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: Queue, MaxAttempts: maxAttempts}
}

// Message is one inbox entry to write. Never put an amount in it.
type Message struct {
	MemberID       string
	Type           string
	ContributionID string    // review outcomes only
	Month          time.Time // final boards only
	Title, Body    string
}

// Notification is one inbox entry.
type Notification struct {
	ID, Type, Title, Body string
	ContributionID        *string
	Month                 *time.Time
	CreatedAt             time.Time
	ReadAt                *time.Time
}

// Service writes, lists and delivers messages.
type Service struct {
	db    *pgxpool.Pool
	queue *river.Client[pgx.Tx]
	push  Sender
	now   func() time.Time
	log   *slog.Logger
}

// Options configures a Service. With no Push, messages reach the inbox only.
type Options struct {
	DB     *pgxpool.Pool
	Push   Sender
	Now    func() time.Time
	Logger *slog.Logger
}

// NewService builds a Service.
func NewService(o Options) (*Service, error) {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	// No queues or workers here: this client only adds jobs.
	queue, err := river.NewClient(riverpgxv5.New(o.DB), &river.Config{Logger: o.Logger})
	if err != nil {
		return nil, fmt.Errorf("notify: %w", err)
	}
	return &Service{db: o.DB, queue: queue, push: o.Push, now: o.Now, log: o.Logger}, nil
}

// Create writes messages and queues their pushes in tx. A nudge or board
// result the member already has is skipped.
func (s *Service) Create(ctx context.Context, tx pgx.Tx, messages ...Message) (int, error) {
	if len(messages) == 0 {
		return 0, nil
	}
	n := len(messages)
	memberIDs, types, titles, bodies := make([]string, n), make([]string, n), make([]string, n), make([]string, n)
	contributions, months := make([]*string, n), make([]*time.Time, n)
	for i := range messages {
		m := &messages[i]
		memberIDs[i], types[i], titles[i], bodies[i] = m.MemberID, m.Type, m.Title, m.Body
		if m.ContributionID != "" {
			contributions[i] = &m.ContributionID
		}
		if !m.Month.IsZero() {
			months[i] = &m.Month
		}
	}
	rows, err := tx.Query(ctx,
		`INSERT INTO notification (member_id, type, title, body, contribution_id, leaderboard_month, created_at)
		 SELECT *, $7::timestamptz FROM unnest($1::uuid[], $2::text[], $3::text[], $4::text[], $5::uuid[], $6::date[])
		 ON CONFLICT DO NOTHING RETURNING id`, memberIDs, types, titles, bodies, contributions, months, s.now())
	if err != nil {
		return 0, fmt.Errorf("notify: writing: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, fmt.Errorf("notify: writing: %w", err)
	}
	if len(ids) == 0 {
		return 0, nil
	}
	jobs := make([]river.InsertManyParams, len(ids))
	for i, id := range ids {
		jobs[i] = river.InsertManyParams{Args: SendArgs{NotificationID: id}}
	}
	if _, err := s.queue.InsertManyFastTx(ctx, tx, jobs); err != nil {
		return 0, fmt.Errorf("notify: queueing: %w", err)
	}
	return len(ids), nil
}

// Page is one page of the inbox, newest first.
type Page struct {
	Items  []Notification
	Next   string // the last item's id; empty on the last page
	Unread int
}

const defaultLimit = 20

// Filter narrows the inbox. Nil fields don't.
type Filter struct {
	Read     *bool
	From, To *time.Time // whole days in Accra, both included
}

// dayStart is midnight in Accra on a date, plus some days.
func dayStart(d *time.Time, plus int) *time.Time {
	if d == nil {
		return nil
	}
	t := time.Date(d.Year(), d.Month(), d.Day()+plus, 0, 0, 0, 0, members.Accra)
	return &t
}

// List pages through a member's inbox.
func (s *Service) List(ctx context.Context, memberID, cursor string, limit int, f Filter) (Page, error) {
	if limit <= 0 || limit > 100 {
		limit = defaultLimit
	}
	var after *string
	if cursor != "" {
		if _, err := uuid.Parse(cursor); err != nil {
			return Page{}, httpx.Validation("Bad cursor", httpx.FieldError{Field: "cursor", Code: "bad_format"})
		}
		after = &cursor
	}
	rows, err := s.db.Query(ctx,
		`SELECT id, type, title, body, contribution_id, leaderboard_month, created_at, read_at FROM notification
		 WHERE member_id = $1 AND ($2::uuid IS NULL OR (created_at, id) <
		       (SELECT c.created_at, c.id FROM notification c WHERE c.id = $2 AND c.member_id = $1))
		   AND ($4::boolean IS NULL OR (read_at IS NOT NULL) = $4)
		   AND ($5::timestamptz IS NULL OR created_at >= $5)
		   AND ($6::timestamptz IS NULL OR created_at < $6)
		 ORDER BY created_at DESC, id DESC LIMIT $3`, memberID, after, limit+1, f.Read, dayStart(f.From, 0), dayStart(f.To, 1))
	if err != nil {
		return Page{}, err
	}
	var p Page
	if p.Items, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Notification]); err != nil {
		return Page{}, err
	}
	if len(p.Items) > limit {
		p.Items = p.Items[:limit]
		p.Next = p.Items[limit-1].ID
	}
	p.Unread, err = Unread(ctx, s.db, memberID)
	return p, err
}

// MarkAllRead marks everything in the inbox read.
func (s *Service) MarkAllRead(ctx context.Context, memberID string) error {
	_, err := s.db.Exec(ctx, `UPDATE notification SET read_at = $2 WHERE member_id = $1 AND read_at IS NULL`, memberID, s.now())
	return err
}

// Unread counts a member's unread messages.
func Unread(ctx context.Context, q interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}, memberID string) (int, error) {
	var n int
	err := q.QueryRow(ctx, `SELECT count(*) FROM notification WHERE member_id = $1 AND read_at IS NULL`, memberID).Scan(&n)
	return n, err
}

// MarkRead marks one message read. Reading it again changes nothing.
func (s *Service) MarkRead(ctx context.Context, memberID, id string) error {
	tag, err := s.db.Exec(ctx,
		`UPDATE notification SET read_at = coalesce(read_at, $3) WHERE id = $1 AND member_id = $2`, id, memberID, s.now())
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// RegisterDevice stores where to push for this session. A session has one
// token, and a token belongs to whoever registered it last, so a shared
// phone never gets the previous member's messages.
func (s *Service) RegisterDevice(ctx context.Context, memberID string, sessionID int64, token, platform string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM device_token WHERE token = $1 AND session_id <> $2`, token, sessionID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx,
			`INSERT INTO device_token (member_id, session_id, token, platform, created_at, last_seen_at)
			 VALUES ($1, $2, $3, $4, $5, $5)
			 ON CONFLICT (session_id) DO UPDATE SET token = excluded.token, platform = excluded.platform, last_seen_at = excluded.last_seen_at`,
			memberID, sessionID, token, platform, s.now())
		return err
	})
}

// Preferences are the pushes a member can switch off. Review outcomes
// always go out.
type Preferences struct {
	Nudge, Board bool
}

// Preferences returns a member's choices. Everything starts on.
func (s *Service) Preferences(ctx context.Context, memberID string) (Preferences, error) {
	var p Preferences
	err := s.db.QueryRow(ctx,
		`SELECT coalesce(bool_and(enabled) FILTER (WHERE type = 'monthly_nudge'), true),
		        coalesce(bool_and(enabled) FILTER (WHERE type = 'leaderboard_final'), true)
		 FROM notification_preference WHERE member_id = $1`, memberID).Scan(&p.Nudge, &p.Board)
	return p, err
}

// SetPreferences changes the choices that aren't nil.
func (s *Service) SetPreferences(ctx context.Context, memberID string, nudge, board *bool) (Preferences, error) {
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		for _, c := range []struct {
			kind string
			on   *bool
		}{{TypeNudge, nudge}, {TypeBoard, board}} {
			if c.on == nil {
				continue
			}
			if _, err := tx.Exec(ctx,
				`INSERT INTO notification_preference (member_id, type, enabled) VALUES ($1, $2, $3)
				 ON CONFLICT (member_id, type) DO UPDATE SET enabled = excluded.enabled`, memberID, c.kind, *c.on); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Preferences{}, err
	}
	return s.Preferences(ctx, memberID)
}

type device struct {
	id    int64
	token string
}

// Deliver pushes one message to every phone the member is signed in on. It
// counts as sent if any phone took it, so a retry never repeats a push. An
// error means try again; last says there are no more tries.
func (s *Service) Deliver(ctx context.Context, id string, last bool) error {
	var (
		p        Push
		memberID string
		enabled  bool
		contrib  *string
		month    *time.Time
	)
	err := s.db.QueryRow(ctx,
		`SELECT n.member_id, n.type, n.title, n.body, n.contribution_id, n.leaderboard_month, coalesce(f.enabled, true)
		 FROM notification n LEFT JOIN notification_preference f ON f.member_id = n.member_id AND f.type = n.type
		 WHERE n.id = $1 AND n.sent_at IS NULL AND n.failed_at IS NULL`, id).
		Scan(&memberID, &p.Type, &p.Title, &p.Body, &contrib, &month, &enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	switch {
	case !enabled:
		return s.fail(ctx, id, reasonSwitchedOff)
	case s.push == nil:
		return s.fail(ctx, id, reasonPushOff)
	}
	p.NotificationID = id
	if contrib != nil {
		p.ContributionID = *contrib
	}
	if month != nil {
		p.Month = month.Format(monthLayout)
	}

	rows, err := s.db.Query(ctx,
		`SELECT d.id, d.token FROM device_token d JOIN member_session m ON m.id = d.session_id
		 WHERE d.member_id = $1 AND m.revoked_at IS NULL AND m.expires_at > $2 ORDER BY d.id`, memberID, s.now())
	if err != nil {
		return err
	}
	devices, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (device, error) {
		var d device
		return d, r.Scan(&d.id, &d.token)
	})
	if err != nil {
		return err
	}

	sent, reason := false, reasonNoDevice
	var retry error
	for _, d := range devices {
		err := s.push.Send(ctx, d.token, p)
		var refused *RefusedError
		switch {
		case err == nil:
			sent = true
		case errors.Is(err, ErrDeadToken):
			// Only if it's still the token we tried.
			if _, err := s.db.Exec(ctx, `DELETE FROM device_token WHERE id = $1 AND token = $2`, d.id, d.token); err != nil {
				return err
			}
		case errors.As(err, &refused):
			reason = refused.Code
		default:
			retry, reason = err, "unreachable"
		}
	}
	switch {
	case sent:
		_, err = s.db.Exec(ctx, `UPDATE notification SET sent_at = $2 WHERE id = $1`, id, s.now())
		return err
	case retry != nil && !last:
		return retry
	default:
		return s.fail(ctx, id, reason)
	}
}

func (s *Service) fail(ctx context.Context, id, reason string) error {
	_, err := s.db.Exec(ctx, `UPDATE notification SET failed_at = $2, failure_reason = $3 WHERE id = $1`, id, s.now(), reason)
	return err
}

// DeleteOldDevices removes tokens whose session has ended. They already get
// nothing; this just stops us keeping them.
func (s *Service) DeleteOldDevices(ctx context.Context) (int, error) {
	tag, err := s.db.Exec(ctx,
		`DELETE FROM device_token d USING member_session m
		 WHERE m.id = d.session_id AND (m.revoked_at IS NOT NULL OR m.expires_at <= $1)`, s.now())
	return int(tag.RowsAffected()), err
}
