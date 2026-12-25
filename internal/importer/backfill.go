package importer

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1-Million-Club/one-million-backend/internal/progress"
)

const statusVoided = "voided"

// Backfill reason and problem codes.
const (
	ReasonMemberNotFound   = "member_not_found"
	WarningMonthVoided     = "month_voided_earlier"
	reasonSheetChanged     = "sheet_changed"
	reasonRemovedFromSheet = "removed_from_sheet"
	backfillDayOfMonth     = 15
)

// BackfillOptions controls a backfill import.
type BackfillOptions struct {
	DryRun     bool
	FileSHA256 []byte
	Year       int // the year the sheet's January–December columns belong to
}

// BackfillResult summarises a backfill. It holds counts and problems only.
type BackfillResult struct {
	RunID     int64
	DryRun    bool
	Read      int
	Members   int // members whose months were processed
	Created   int // contributions created
	Updated   int // contributions whose amount changed
	Voided    int // contributions voided because the month is now blank
	Unchanged int
	Refused   []Problem
	Warnings  []Problem
}

type existingBackfill struct {
	id     string
	amount int64
	status string
}

// ImportBackfill turns each month with an amount into one approved contribution,
// matched to members by phone. Re-running is safe: amounts that changed are
// updated, months that went blank are voided, nothing is ever deleted.
func ImportBackfill(ctx context.Context, pool *pgxpool.Pool, sheet *Sheet, opts BackfillOptions) (*BackfillResult, error) {
	if opts.Year < 2020 || opts.Year > 2100 {
		return nil, fmt.Errorf("year %d is out of range", opts.Year)
	}
	res := &BackfillResult{
		DryRun: opts.DryRun, Read: sheet.Read,
		Refused:  append([]Problem(nil), sheet.Refused...),
		Warnings: append([]Problem(nil), sheet.Warnings...),
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("starting transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := tx.QueryRow(ctx,
		`INSERT INTO import_run (kind, file_sha256, is_dry_run, actor_kind)
		 VALUES ('backfill', $1, $2, 'system') RETURNING id`,
		opts.FileSHA256, opts.DryRun,
	).Scan(&res.RunID); err != nil {
		return nil, fmt.Errorf("recording import run: %w", err)
	}
	if err := auditImport(ctx, tx, "import.started", res.RunID); err != nil {
		return nil, err
	}

	data, err := tx.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("starting savepoint: %w", err)
	}
	for i := range sheet.Rows {
		row := &sheet.Rows[i]
		if err := backfillRow(ctx, data, row, opts.Year, res); err != nil {
			return nil, fmt.Errorf("line %d: %w", row.Line, err)
		}
	}
	if opts.DryRun {
		err = data.Rollback(ctx)
	} else {
		err = data.Commit(ctx)
	}
	if err != nil {
		return nil, fmt.Errorf("closing savepoint: %w", err)
	}

	if err := recordProblems(ctx, tx, res.RunID, res.Refused, res.Warnings); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx,
		`UPDATE import_run SET rows_read = $2, rows_created = $3, rows_updated = $4,
		        rows_voided = $5, rows_refused = $6, finished_at = now()
		 WHERE id = $1`,
		res.RunID, res.Read, res.Created, res.Updated, res.Voided, len(res.Refused),
	); err != nil {
		return nil, fmt.Errorf("finishing import run: %w", err)
	}
	if err := auditImport(ctx, tx, "import.finished", res.RunID); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("committing: %w", err)
	}
	return res, nil
}

func backfillRow(ctx context.Context, tx pgx.Tx, row *Row, year int, res *BackfillResult) error {
	var memberID string
	err := tx.QueryRow(ctx, `SELECT id FROM member WHERE phone = $1`, row.Phone).Scan(&memberID)
	if errors.Is(err, pgx.ErrNoRows) {
		res.Refused = append(res.Refused, Problem{
			Line: row.Line, Column: headerPhone, Code: ReasonMemberNotFound, Hint: MaskPhone(row.Phone),
		})
		return nil
	}
	if err != nil {
		return fmt.Errorf("finding member: %w", err)
	}
	res.Members++

	existing, err := loadBackfill(ctx, tx, memberID, year)
	if err != nil {
		return err
	}

	before := res.Created + res.Updated + res.Voided
	for m := 0; m < monthsInYear; m++ {
		month := time.Date(year, time.Month(m+1), 1, 0, 0, 0, 0, time.UTC)
		prev, had := existing[month]
		amount := row.Months[m]

		switch {
		case amount == nil && !had:
			// Nothing then, nothing now.
		case amount == nil && had && prev.status == statusVoided:
			res.Unchanged++
		case amount == nil && had:
			if err := voidBackfill(ctx, tx, prev, res.RunID); err != nil {
				return err
			}
			res.Voided++
		case !had:
			if err := createBackfill(ctx, tx, memberID, month, *amount, res.RunID); err != nil {
				return err
			}
			res.Created++
		case prev.status == statusVoided:
			// A voided entry is final; a new amount for that month needs a person to look.
			res.Warnings = append(res.Warnings, Problem{
				Line: row.Line, Column: expectedHeader[colMonth+m], Code: WarningMonthVoided,
			})
		case prev.amount == *amount:
			res.Unchanged++
		default:
			if err := updateBackfill(ctx, tx, prev, *amount, res.RunID); err != nil {
				return err
			}
			res.Updated++
		}
	}
	if changed := res.Created + res.Updated + res.Voided; changed > before {
		return progress.Refresh(ctx, tx, memberID, year, time.Now())
	}
	return nil
}

func loadBackfill(ctx context.Context, tx pgx.Tx, memberID string, year int) (map[time.Time]existingBackfill, error) {
	rows, err := tx.Query(ctx,
		`SELECT id, backfill_month, amount_minor, status FROM contribution
		 WHERE member_id = $1 AND backfill_month >= make_date($2, 1, 1) AND backfill_month < make_date($2 + 1, 1, 1)
		 FOR UPDATE`,
		memberID, year)
	if err != nil {
		return nil, fmt.Errorf("loading backfill: %w", err)
	}
	defer rows.Close()

	out := map[time.Time]existingBackfill{}
	for rows.Next() {
		var (
			b     existingBackfill
			month time.Time
		)
		if err := rows.Scan(&b.id, &month, &b.amount, &b.status); err != nil {
			return nil, fmt.Errorf("reading backfill: %w", err)
		}
		out[time.Date(month.Year(), month.Month(), 1, 0, 0, 0, 0, time.UTC)] = b
	}
	return out, rows.Err()
}

func createBackfill(ctx context.Context, tx pgx.Tx, memberID string, month time.Time, amount, runID int64) error {
	date := month.AddDate(0, 0, backfillDayOfMonth-1)
	var id string
	if err := tx.QueryRow(ctx,
		`INSERT INTO contribution (member_id, amount_minor, type, contribution_date, status, source, import_run_id, backfill_month)
		 VALUES ($1, $2, 'unspecified', $3, 'approved', 'backfill', $4, $5) RETURNING id`,
		memberID, amount, date, runID, month,
	).Scan(&id); err != nil {
		return fmt.Errorf("creating backfill contribution: %w", err)
	}
	return revise(ctx, tx, id, "backfilled", "approved", runID, "",
		map[string]any{"amountMinor": []any{nil, amount}, "contributionDate": []any{nil, date.Format(time.DateOnly)}})
}

func updateBackfill(ctx context.Context, tx pgx.Tx, prev existingBackfill, amount, runID int64) error {
	if _, err := tx.Exec(ctx, `UPDATE contribution SET amount_minor = $2 WHERE id = $1`, prev.id, amount); err != nil {
		return fmt.Errorf("updating backfill amount: %w", err)
	}
	return revise(ctx, tx, prev.id, "backfilled", prev.status, runID, reasonSheetChanged,
		map[string]any{"amountMinor": []any{prev.amount, amount}})
}

func voidBackfill(ctx context.Context, tx pgx.Tx, prev existingBackfill, runID int64) error {
	if _, err := tx.Exec(ctx,
		`UPDATE contribution SET status = 'voided', voided_actor_kind = 'system',
		        void_reason_code = $2, void_reason_label = 'Removed from the cohort sheet'
		 WHERE id = $1`,
		prev.id, reasonRemovedFromSheet,
	); err != nil {
		return fmt.Errorf("voiding backfill: %w", err)
	}
	return revise(ctx, tx, prev.id, statusVoided, statusVoided, runID, reasonRemovedFromSheet,
		map[string]any{"status": []any{prev.status, statusVoided}})
}

func revise(ctx context.Context, tx pgx.Tx, contributionID, kind, statusAfter string, runID int64, reason string, changes map[string]any) error {
	if _, err := tx.Exec(ctx,
		`INSERT INTO contribution_revision (contribution_id, kind, status_after, import_run_id, changes, actor_kind, reason_code)
		 VALUES ($1, $2, $3, $4, $5, 'system', nullif($6, ''))`,
		contributionID, kind, statusAfter, runID, changes, reason,
	); err != nil {
		return fmt.Errorf("writing revision: %w", err)
	}
	return nil
}
