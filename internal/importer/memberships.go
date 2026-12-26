package importer

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Reason codes for rows of a membership list.
const (
	ReasonUnknownMember   = "not_a_member"
	ReasonMembershipEnded = "membership_ended"
)

// ReadList reads the list of who is active for a year: any CSV with a
// PHONE NUMBER column. Other columns are ignored.
func ReadList(r io.Reader) (*Sheet, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true
	header, err := cr.Read()
	if err != nil {
		return nil, fmt.Errorf("reading header: %w", err)
	}
	col := -1
	for i, h := range header {
		if strings.EqualFold(strings.TrimSpace(strings.TrimPrefix(h, "\xef\xbb\xbf")), headerPhone) {
			col = i
			break
		}
	}
	if col < 0 {
		return nil, fmt.Errorf("%w: there's no %q column", ErrBadHeader, headerPhone)
	}

	list := &Sheet{}
	seen := map[string]int{}
	for line := 2; ; line++ {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			return list, nil
		}
		if err != nil {
			return nil, fmt.Errorf("reading line %d: %w", line, err)
		}
		if isBlank(rec) {
			continue
		}
		list.Read++
		refuse := func(code, hint string) {
			list.Refused = append(list.Refused, Problem{Line: line, Column: headerPhone, Code: code, Hint: hint})
		}
		if col >= len(rec) || strings.TrimSpace(rec[col]) == "" {
			refuse(ReasonMissingPhone, "")
			continue
		}
		phone, region, ok := NormalizePhone(rec[col])
		if !ok {
			refuse(ReasonInvalidPhone, MaskPhone(rec[col]))
			continue
		}
		if first, dup := seen[phone]; dup {
			refuse(ReasonDuplicatePhone, fmt.Sprintf("same phone as line %d", first))
			continue
		}
		seen[phone] = line
		if region != "" {
			list.Warnings = append(list.Warnings, Problem{
				Line: line, Column: headerPhone, Code: WarningCountryAssumed,
				Hint: "read as a " + region + " number; the list is missing the +",
			})
		}
		list.Rows = append(list.Rows, Row{Line: line, Phone: phone})
	}
}

// MembershipOptions controls a membership import.
type MembershipOptions struct {
	DryRun     bool
	FileSHA256 []byte
	Year       int
}

// ImportMemberships makes each listed member active for the year, creating
// the year's cohort if needed. It never creates a member or ends a
// membership, and running the same list again changes nothing.
func ImportMemberships(ctx context.Context, pool *pgxpool.Pool, list *Sheet, opts MembershipOptions) (*MemberResult, error) {
	if opts.Year < 2027 || opts.Year > 2100 {
		return nil, fmt.Errorf("year %d is out of range", opts.Year)
	}
	res := &MemberResult{DryRun: opts.DryRun, Read: list.Read, Warnings: list.Warnings}
	res.Refused = append(res.Refused, list.Refused...)

	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx,
			`INSERT INTO import_run (kind, file_sha256, is_dry_run, actor_kind)
			 VALUES ('memberships', $1, $2, 'system') RETURNING id`, opts.FileSHA256, opts.DryRun).Scan(&res.RunID); err != nil {
			return fmt.Errorf("recording import run: %w", err)
		}
		if err := auditImport(ctx, tx, "import.started", res.RunID); err != nil {
			return err
		}
		// A dry run undoes the memberships but keeps the run and its problems.
		data, err := tx.Begin(ctx)
		if err != nil {
			return fmt.Errorf("starting savepoint: %w", err)
		}
		if err := activate(ctx, data, list.Rows, opts.Year, res); err != nil {
			return err
		}
		if opts.DryRun {
			err = data.Rollback(ctx)
		} else {
			err = data.Commit(ctx)
		}
		if err != nil {
			return fmt.Errorf("closing savepoint: %w", err)
		}
		if err := recordProblems(ctx, tx, res.RunID, res.Refused, res.Warnings); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`UPDATE import_run SET rows_read = $2, rows_created = $3, rows_refused = $4, finished_at = now() WHERE id = $1`,
			res.RunID, res.Read, res.Created, len(res.Refused)); err != nil {
			return fmt.Errorf("finishing import run: %w", err)
		}
		return auditImport(ctx, tx, "import.finished", res.RunID)
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

func activate(ctx context.Context, tx pgx.Tx, rows []Row, year int, res *MemberResult) error {
	if _, err := tx.Exec(ctx,
		`INSERT INTO cohort (year, name, starts_on) VALUES ($1::int, $1::int::text, make_date($1::int, 1, 1)) ON CONFLICT (year) DO NOTHING`, year); err != nil {
		return fmt.Errorf("creating cohort: %w", err)
	}
	for i := range rows {
		r := &rows[i]
		var memberID string
		var status *string
		err := tx.QueryRow(ctx,
			`SELECT m.id, p.status FROM member m
			 JOIN cohort c ON c.year = $2
			 LEFT JOIN membership_period p ON p.member_id = m.id AND p.cohort_id = c.id
			 WHERE m.phone = $1`, r.Phone, year).Scan(&memberID, &status)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			res.Refused = append(res.Refused, Problem{Line: r.Line, Column: headerPhone, Code: ReasonUnknownMember, Hint: MaskPhone(r.Phone)})
			continue
		case err != nil:
			return fmt.Errorf("line %d: finding member: %w", r.Line, err)
		case status != nil && *status == "active":
			res.Unchanged++
			continue
		case status != nil:
			res.Refused = append(res.Refused, Problem{Line: r.Line, Column: headerPhone, Code: ReasonMembershipEnded, Hint: MaskPhone(r.Phone)})
			continue
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO membership_period (member_id, cohort_id) SELECT $1, id FROM cohort WHERE year = $2`, memberID, year); err != nil {
			return fmt.Errorf("line %d: creating membership: %w", r.Line, err)
		}
		res.Created++
	}
	return nil
}
