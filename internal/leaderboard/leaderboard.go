// Package leaderboard ranks the year's active members by monthly pace, and
// locks each month's board on the 5th of the next (DB-33).
package leaderboard

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1-Million-Club/one-million-backend/internal/members"
	"github.com/1-Million-Club/one-million-backend/internal/notify"
	"github.com/1-Million-Club/one-million-backend/internal/platform/httpx"
)

const (
	lockDay     = 5
	basisPoints = 10_000
	lastWinged  = 7
)

// Movement is how a rank compares with last month's.
type Movement string

// The movements.
const (
	Up   Movement = "up"
	Down Movement = "down"
	Same Movement = "same"
	New  Movement = "new"
)

// badge is the picture beside a rank: winged down to 7th, grey after it, and
// none for a member with nothing approved.
func badge(rank, paceBP int) string {
	switch {
	case paceBP <= 0:
		return ""
	case rank <= lastWinged:
		return "winged"
	default:
		return "grey"
	}
}

// Entry is one member's place on a board.
type Entry struct {
	MemberID     string
	Rank         int
	PreviousRank int // 0 if they weren't ranked last month
	Movement     Movement
	Medal        string // locked boards only
	DisplayName  string
	AvatarSeed   string
	PaceBP       int

	approved, share int64 // live boards only, for Impact
}

// Badge is the picture beside this entry, or "".
func (e *Entry) Badge() string { return badge(e.Rank, e.PaceBP) }

// Board is one month's ranking.
type Board struct {
	Month    time.Time
	Locked   bool
	LocksAt  time.Time
	LockedAt time.Time // zero on a live board, or if nobody was ranked
	Entries  []Entry
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// Service reads and locks boards.
type Service struct {
	db  *pgxpool.Pool
	now func() time.Time
}

// NewService builds a Service. A nil now means the real clock.
func NewService(db *pgxpool.Pool, now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{db: db, now: now}
}

func monthOf(t time.Time) time.Time {
	t = t.In(members.Accra)
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// locksAt is 00:00 in Accra on the 5th of the month after.
func locksAt(month time.Time) time.Time {
	return time.Date(month.Year(), month.Month()+1, lockDay, 0, 0, 0, 0, members.Accra)
}

// ranked works out a month's board from approved entries: $1 is the month
// and $2 the moment it ended. Left out: lapsed members, those with no target
// month or past it, and those who reached the million before the month ended.
const ranked = `
	SELECT x.*, rank() OVER (ORDER BY x.pace_bp DESC)::int AS rank FROM (
	  SELECT c.id AS cohort_id, m.id AS member_id, m.name, m.username, m.avatar_seed,
	         m.show_real_name AND m.erased_at IS NULL AS real_name,
	         coalesce(s.total, 0) AS approved, g.monthly_share_minor AS share,
	         least(coalesce(s.total, 0) * 10000 / g.monthly_share_minor, 2147483647)::int AS pace_bp
	  FROM cohort c
	  JOIN membership_period p ON p.cohort_id = c.id AND p.status = 'active'
	  JOIN member m ON m.id = p.member_id
	  JOIN member_progress g ON g.member_id = m.id AND g.year = c.year
	  LEFT JOIN (
	    SELECT member_id, sum(amount_minor)::bigint AS total FROM contribution
	    WHERE status = 'approved' AND contribution_date >= $1::date AND contribution_date < ($1::date + interval '1 month')::date
	    GROUP BY member_id
	  ) s ON s.member_id = m.id
	  WHERE c.year = extract(year FROM $1::date)
	    AND g.monthly_share_minor > 0 AND g.target_month_used >= $1::date
	    AND (g.reached_at IS NULL OR g.reached_at >= $2::timestamptz)
	) x`

func monthEnd(month time.Time) time.Time {
	return time.Date(month.Year(), month.Month()+1, 1, 0, 0, 0, 0, members.Accra)
}

func live(ctx context.Context, q querier, month time.Time) ([]Entry, error) {
	rows, err := q.Query(ctx,
		`SELECT member_id, rank, name, username, real_name, avatar_seed, pace_bp, approved, share
		 FROM (`+ranked+`) r ORDER BY rank, member_id`, month, monthEnd(month))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Entry, error) {
		var (
			e              Entry
			name, username string
			realName       bool
		)
		err := r.Scan(&e.MemberID, &e.Rank, &name, &username, &realName, &e.AvatarSeed, &e.PaceBP, &e.approved, &e.share)
		e.DisplayName = members.DisplayName(name, username, realName)
		return e, err
	})
}

func locked(ctx context.Context, q querier, month time.Time) (entries []Entry, at time.Time, err error) {
	rows, err := q.Query(ctx,
		`SELECT r.member_id, r.rank, m.name, m.username, m.show_real_name AND m.erased_at IS NULL, m.avatar_seed,
		        r.pace_bp, coalesce(r.medal, ''), r.locked_at
		 FROM leaderboard_result r
		 JOIN cohort c ON c.id = r.cohort_id AND c.year = extract(year FROM $1::date)
		 JOIN member m ON m.id = r.member_id
		 WHERE r.month = $1 ORDER BY r.rank, r.member_id`, month)
	if err != nil {
		return nil, at, err
	}
	entries, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Entry, error) {
		var (
			e              Entry
			name, username string
			realName       bool
		)
		err := r.Scan(&e.MemberID, &e.Rank, &name, &username, &realName, &e.AvatarSeed, &e.PaceBP, &e.Medal, &at)
		e.DisplayName = members.DisplayName(name, username, realName)
		return e, err
	})
	return entries, at, err
}

// ranks returns a month's ranking without movement. Last month stays live
// until the job has locked it, even if the job runs late.
func (s *Service) ranks(ctx context.Context, month time.Time) (Board, error) {
	thisMonth := monthOf(s.now())
	b := Board{Month: month, LocksAt: locksAt(month)}
	var err error
	if month.Before(thisMonth) {
		if b.Entries, b.LockedAt, err = locked(ctx, s.db, month); err != nil {
			return Board{}, fmt.Errorf("leaderboard: reading a locked month: %w", err)
		}
		if len(b.Entries) > 0 || month.Before(thisMonth.AddDate(0, -1, 0)) {
			b.Locked = true
			return b, nil
		}
	}
	if b.Entries, err = live(ctx, s.db, month); err != nil {
		return Board{}, fmt.Errorf("leaderboard: ranking: %w", err)
	}
	return b, nil
}

// Board returns the board for a month, or the current one if month is zero.
func (s *Service) Board(ctx context.Context, month time.Time) (Board, error) {
	thisMonth := monthOf(s.now())
	if month.IsZero() {
		month = thisMonth
	}
	if month.After(thisMonth) {
		return Board{}, httpx.Validation("That month hasn't started", httpx.FieldError{Field: "month", Code: "out_of_range"})
	}
	b, err := s.ranks(ctx, month)
	if err != nil {
		return Board{}, err
	}
	last, err := s.ranks(ctx, month.AddDate(0, -1, 0))
	if err != nil {
		return Board{}, err
	}
	before := make(map[string]int, len(last.Entries))
	for i := range last.Entries {
		before[last.Entries[i].MemberID] = last.Entries[i].Rank
	}
	for i := range b.Entries {
		e := &b.Entries[i]
		e.PreviousRank = before[e.MemberID]
		e.Movement = movement(e.PreviousRank, e.Rank)
	}
	return b, nil
}

func movement(before, now int) Movement {
	switch {
	case before == 0:
		return New
	case now < before:
		return Up
	case now > before:
		return Down
	default:
		return Same
	}
}

// Lock stores last month's board once the 5th has come, and returns how many
// members it ranked. Each of them gets a message with their result. It does
// nothing if the month is already locked.
func (s *Service) Lock(ctx context.Context, inbox *notify.Service) (int, error) {
	now := s.now()
	month := monthOf(now).AddDate(0, -1, 0)
	if now.Before(locksAt(month)) {
		return 0, nil
	}
	n := 0
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var done bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM leaderboard_result WHERE month = $1)`, month).Scan(&done); err != nil || done {
			return err
		}
		// Nobody gets a medal for a month they put nothing in.
		rows, err := tx.Query(ctx,
			`INSERT INTO leaderboard_result (cohort_id, month, member_id, rank, pace_bp, medal, locked_at)
			 SELECT cohort_id, $1, member_id, rank, pace_bp,
			        CASE WHEN pace_bp > 0 THEN (ARRAY['gold', 'silver', 'bronze'])[rank] END, $3
			 FROM (`+ranked+`) r
			 RETURNING member_id, rank, coalesce(medal, '')`, month, monthEnd(month), now)
		if err != nil {
			return err
		}
		messages, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (notify.Message, error) {
			var (
				memberID, medal string
				rank            int
			)
			err := r.Scan(&memberID, &rank, &medal)
			return notify.BoardFinal(memberID, month, rank, medal), err
		})
		if err != nil {
			return err
		}
		n = len(messages)
		_, err = inbox.Create(ctx, tx, messages...)
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("leaderboard: locking: %w", err)
	}
	return n, nil
}

// Impact is what one approved entry did to the member's rank.
type Impact struct {
	Month         time.Time
	Before, After int
	Badge         string // beside the new rank
}

// Impact compares the member's rank with and without one approved entry. It
// returns nil once the month has locked, or if the member isn't ranked.
func (s *Service) Impact(ctx context.Context, memberID string, date time.Time, amountMinor int64) (*Impact, error) {
	month := time.Date(date.Year(), date.Month(), 1, 0, 0, 0, 0, time.UTC)
	if now := s.now(); month.After(monthOf(now)) || !now.Before(locksAt(month)) {
		return nil, nil
	}
	entries, err := live(ctx, s.db, month)
	if err != nil {
		return nil, fmt.Errorf("leaderboard: working out impact: %w", err)
	}
	for i := range entries {
		me := &entries[i]
		if me.MemberID != memberID {
			continue
		}
		without := int((me.approved - amountMinor) * basisPoints / me.share)
		out := &Impact{Month: month, Before: 1, After: me.Rank, Badge: me.Badge()}
		for j := range entries {
			if j != i && entries[j].PaceBP > without {
				out.Before++
			}
		}
		return out, nil
	}
	return nil, nil
}
