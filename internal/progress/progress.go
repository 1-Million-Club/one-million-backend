// Package progress keeps member_progress: each member's share of the million
// for a year, and what's been approved so far (DB-18, DB-32).
package progress

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TargetMinor is the fixed target: GHS 1,000,000 in pesewas.
const TargetMinor int64 = 100_000_000

const monthsInYear = 12

// MonthlyShare is what a member needs each month of year to reach the
// million by target: what was left on 1 January, over the months from
// January to the target month, both included, rounded up. It's zero once
// the target month has passed or the million is reached.
func MonthlyShare(basisMinor int64, year int, target time.Time) int64 {
	months := int64((target.Year()-year)*monthsInYear + int(target.Month()))
	left := TargetMinor - basisMinor
	if months <= 0 || left <= 0 {
		return 0
	}
	return (left + months - 1) / months
}

// Refresh brings a member's row for year up to date, in the transaction that
// changed their approved contributions. The total is summed again each time,
// so it can't drift. The first call for a year creates the row and fixes its
// share. A member with no target month has no share, so nothing is written;
// their row is made when they set one.
func Refresh(ctx context.Context, tx pgx.Tx, memberID string, year int, now time.Time) error {
	// Two decisions for one member take turns here, so each sum sees the other.
	var target *time.Time
	if err := tx.QueryRow(ctx, `SELECT target_month FROM member WHERE id = $1 FOR NO KEY UPDATE`, memberID).Scan(&target); err != nil {
		return fmt.Errorf("progress: locking member: %w", err)
	}
	if target == nil {
		return nil
	}

	var basis, total, lifetime int64
	if err := tx.QueryRow(ctx,
		`SELECT coalesce(sum(amount_minor) FILTER (WHERE contribution_date < make_date($2, 1, 1)), 0)::bigint,
		        coalesce(sum(amount_minor) FILTER (WHERE contribution_date >= make_date($2, 1, 1)
		                                             AND contribution_date < make_date($2 + 1, 1, 1)), 0)::bigint,
		        coalesce(sum(amount_minor), 0)::bigint
		 FROM contribution WHERE member_id = $1 AND status = 'approved'`, memberID, year).
		Scan(&basis, &total, &lifetime); err != nil {
		return fmt.Errorf("progress: summing: %w", err)
	}

	tag, err := tx.Exec(ctx,
		`UPDATE member_progress SET approved_total_minor = $3 WHERE member_id = $1 AND year = $2`, memberID, year, total)
	if err != nil {
		return fmt.Errorf("progress: updating: %w", err)
	}
	if tag.RowsAffected() == 0 {
		if _, err := tx.Exec(ctx,
			`INSERT INTO member_progress (member_id, year, monthly_share_minor, share_basis_minor, target_month_used, approved_total_minor)
			 VALUES ($1, $2, $3, $4, $5, $6)`,
			memberID, year, MonthlyShare(basis, year, *target), basis, *target, total); err != nil {
			return fmt.Errorf("progress: creating: %w", err)
		}
	}

	// The million is a lifetime total, so every year's row agrees on it. A
	// withdrawal or void can take a member back under.
	if lifetime >= TargetMinor {
		_, err = tx.Exec(ctx,
			`UPDATE member_progress SET reached_at = coalesce(
			   (SELECT min(reached_at) FROM member_progress WHERE member_id = $1), $2)
			 WHERE member_id = $1 AND reached_at IS NULL`, memberID, now)
	} else {
		_, err = tx.Exec(ctx,
			`UPDATE member_progress SET reached_at = NULL WHERE member_id = $1 AND reached_at IS NOT NULL`, memberID)
	}
	if err != nil {
		return fmt.Errorf("progress: marking the million: %w", err)
	}
	return nil
}

// OpenYear makes the year's row for every active member with a target month
// who doesn't have one, which fixes their share for the year. It runs daily,
// so it does its real work on 1 January and catches late joiners after that.
func OpenYear(ctx context.Context, db *pgxpool.Pool, year int, now time.Time) (int, error) {
	rows, err := db.Query(ctx,
		`SELECT m.id FROM member m
		 JOIN membership_period p ON p.member_id = m.id AND p.status = 'active'
		 JOIN cohort c ON c.id = p.cohort_id AND c.year = $1
		 WHERE m.target_month IS NOT NULL
		   AND NOT EXISTS (SELECT 1 FROM member_progress g WHERE g.member_id = m.id AND g.year = $1)`, year)
	if err != nil {
		return 0, fmt.Errorf("progress: finding members to open: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, fmt.Errorf("progress: finding members to open: %w", err)
	}
	for i, id := range ids {
		if err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error { return Refresh(ctx, tx, id, year, now) }); err != nil {
			return i, err
		}
	}
	return len(ids), nil
}

// Mismatch is a row whose stored total differs from a fresh sum.
type Mismatch struct {
	MemberID           string
	Year               int
	Stored, Calculated int64
}

// Check compares every stored total with a fresh sum. It should find none;
// a mismatch means something changed an approved entry without Refresh.
func Check(ctx context.Context, q interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}) ([]Mismatch, error) {
	rows, err := q.Query(ctx,
		`SELECT p.member_id, p.year, p.approved_total_minor, coalesce(sum(c.amount_minor), 0)::bigint
		 FROM member_progress p
		 LEFT JOIN contribution c ON c.member_id = p.member_id AND c.status = 'approved'
		   AND c.contribution_date >= make_date(p.year, 1, 1) AND c.contribution_date < make_date(p.year + 1, 1, 1)
		 GROUP BY p.id
		 HAVING p.approved_total_minor <> coalesce(sum(c.amount_minor), 0)
		 ORDER BY p.id`)
	if err != nil {
		return nil, errors.Join(errors.New("progress: checking totals"), err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Mismatch, error) {
		var m Mismatch
		err := r.Scan(&m.MemberID, &m.Year, &m.Stored, &m.Calculated)
		return m, err
	})
}
