// Package members holds what a member manages about themselves: the
// target month, and later the profile and avatar.
package members

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"
	_ "time/tzdata" // Africa/Accra even where the OS has no zone files

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1-Million-Club/one-million-backend/internal/platform/httpx"
	"github.com/1-Million-Club/one-million-backend/internal/progress"
)

// TargetMinor is the fixed target: GHS 1,000,000 in pesewas.
const TargetMinor = progress.TargetMinor

// fieldTargetMonth names the field in validation errors.
const fieldTargetMonth = "targetMonth"

// maxYearsOut is how far ahead a target month may be.
const maxYearsOut = 30

// Accra is the club's calendar. "This year" and "this month" are Accra's.
var Accra = mustZone("Africa/Accra")

func mustZone(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

// ErrTargetChangeUsed is returned for a second change in one calendar year.
var ErrTargetChangeUsed = httpx.NewError(http.StatusConflict, "target_change_used",
	"You've already changed your target month this year")

// Target is a member's target. Month is zero until first set. CanChangeFrom
// is zero when the member may change the month now.
type Target struct {
	Month         time.Time
	CanChangeFrom time.Time
}

// Service manages member settings.
type Service struct {
	db  *pgxpool.Pool
	now func() time.Time
	log *slog.Logger
}

// Options configures a Service.
type Options struct {
	DB     *pgxpool.Pool
	Logger *slog.Logger
	Now    func() time.Time
}

// NewService builds a Service.
func NewService(o Options) *Service {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return &Service{db: o.DB, now: o.Now, log: o.Logger}
}

func monthOf(t time.Time) time.Time {
	t = t.In(Accra)
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// changedThisYear reports whether the member used this year's change.
func changedThisYear(ctx context.Context, q querier, memberID string, year int) (bool, error) {
	var used bool
	err := q.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM target_change
		 WHERE member_id = $1 AND change_year = $2 AND kind = 'change' AND actor_kind = 'member')`,
		memberID, year).Scan(&used)
	return used, err
}

func nextJanuary(year int) time.Time { return time.Date(year+1, 1, 1, 0, 0, 0, 0, time.UTC) }

// GetTarget returns the member's target.
func (s *Service) GetTarget(ctx context.Context, memberID string) (Target, error) {
	return LoadTarget(ctx, s.db, memberID, s.now())
}

// LoadTarget reads a member's target as of now.
func LoadTarget(ctx context.Context, q querier, memberID string, now time.Time) (Target, error) {
	year := now.In(Accra).Year()
	var month *time.Time
	if err := q.QueryRow(ctx, `SELECT target_month FROM member WHERE id = $1`, memberID).Scan(&month); err != nil {
		return Target{}, err
	}
	used, err := changedThisYear(ctx, q, memberID, year)
	if err != nil {
		return Target{}, err
	}
	var t Target
	if month != nil {
		t.Month = *month
	}
	if used {
		t.CanChangeFrom = nextJanuary(year)
	}
	return t, nil
}

// SetTarget sets the month the first time, or changes it. A member changes
// it at most once per calendar year; the database enforces that too. Setting
// the month it already has changes nothing and uses nothing up.
func (s *Service) SetTarget(ctx context.Context, memberID string, month time.Time) (Target, error) {
	now := s.now()
	thisMonth := monthOf(now)
	year := now.In(Accra).Year()
	month = time.Date(month.Year(), month.Month(), 1, 0, 0, 0, 0, time.UTC)
	if month.Before(thisMonth) {
		return Target{}, httpx.Validation("The target month is in the past",
			httpx.FieldError{Field: fieldTargetMonth, Code: "out_of_range"})
	}
	if month.After(thisMonth.AddDate(maxYearsOut, 0, 0)) {
		return Target{}, httpx.Validation("The target month is more than 30 years away",
			httpx.FieldError{Field: fieldTargetMonth, Code: "out_of_range"})
	}

	var out Target
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var current *time.Time
		if err := tx.QueryRow(ctx, `SELECT target_month FROM member WHERE id = $1 FOR UPDATE`, memberID).Scan(&current); err != nil {
			return err
		}
		used, err := changedThisYear(ctx, tx, memberID, year)
		if err != nil {
			return err
		}
		out.Month = month
		if used {
			out.CanChangeFrom = nextJanuary(year)
		}

		switch {
		case current != nil && current.Equal(month):
			return nil
		case current != nil && used:
			return ErrTargetChangeUsed
		}

		kind := "first_set"
		if current != nil {
			kind = "change"
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO target_change (member_id, kind, old_month, new_month, change_year, actor_kind, by_member_id, changed_at)
			 VALUES ($1, $2, $3, $4, $5, 'member', $1, $6)`,
			memberID, kind, current, month, year, now); err != nil {
			var pg *pgconn.PgError
			if errors.As(err, &pg) && pg.ConstraintName == "target_change_once_a_year" {
				return ErrTargetChangeUsed
			}
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE member SET target_month = $2 WHERE id = $1`, memberID, month); err != nil {
			return err
		}
		if kind == "change" {
			// This year's share stays as it was; the new month applies from January.
			out.CanChangeFrom = nextJanuary(year)
			return nil
		}
		return progress.Refresh(ctx, tx, memberID, year, now)
	})
	if err != nil {
		return Target{}, err
	}
	return out, nil
}
