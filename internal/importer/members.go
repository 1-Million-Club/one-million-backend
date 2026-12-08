package importer

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// MemberOptions controls a member import.
type MemberOptions struct {
	DryRun     bool
	FileSHA256 []byte
	IntakeYear int // the year these members first joined, 2026 for the first sheet
	// IntakeLabel names the group within the year, for example "Cohort 2".
	// Optional. A blank label never wipes a stored one.
	IntakeLabel string
}

// MemberResult summarises a member import. It holds counts and problems only.
type MemberResult struct {
	RunID     int64
	DryRun    bool
	Read      int
	Created   int
	Updated   int
	Unchanged int
	Refused   []Problem
	Warnings  []Problem
}

// ImportMembers creates members that don't exist yet (matched by phone) and
// updates the name, email and group of those that do. It never creates a
// membership: who is active in 2027 comes from a separate list.
//
// The run and its problems are always recorded. In a dry run every member
// change is rolled back, so the database ends up unchanged apart from the log.
func ImportMembers(ctx context.Context, pool *pgxpool.Pool, sheet *Sheet, opts MemberOptions) (*MemberResult, error) {
	if opts.IntakeYear < 2020 || opts.IntakeYear > 2100 {
		return nil, fmt.Errorf("intake year %d is out of range", opts.IntakeYear)
	}
	res := &MemberResult{DryRun: opts.DryRun, Read: sheet.Read, Refused: sheet.Refused, Warnings: sheet.Warnings}

	tx, err := pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("starting transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := tx.QueryRow(ctx,
		`INSERT INTO import_run (kind, file_sha256, is_dry_run, actor_kind)
		 VALUES ('members', $1, $2, 'system') RETURNING id`,
		opts.FileSHA256, opts.DryRun,
	).Scan(&res.RunID); err != nil {
		return nil, fmt.Errorf("recording import run: %w", err)
	}
	if err := auditImport(ctx, tx, "import.started", res.RunID); err != nil {
		return nil, err
	}

	// Member changes happen inside a savepoint so a dry run can undo them
	// while keeping the run record and its problems.
	data, err := tx.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("starting savepoint: %w", err)
	}
	for i := range sheet.Rows {
		if err := upsertMember(ctx, data, &sheet.Rows[i], opts, res); err != nil {
			return nil, fmt.Errorf("line %d: %w", sheet.Rows[i].Line, err)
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
		        rows_refused = $5, finished_at = now()
		 WHERE id = $1`,
		res.RunID, res.Read, res.Created, res.Updated, len(res.Refused),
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

func upsertMember(ctx context.Context, tx pgx.Tx, row *Row, opts MemberOptions, res *MemberResult) error {
	var (
		id                              string
		name, email, tier, group, label *string
	)
	err := tx.QueryRow(ctx,
		`SELECT id, name, email, tier_label, group_label, intake_label FROM member WHERE phone = $1 FOR UPDATE`,
		row.Phone,
	).Scan(&id, &name, &email, &tier, &group, &label)

	switch {
	case errors.Is(err, pgx.ErrNoRows):
		username, err := uniqueUsername(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO member (name, phone, email, tier_label, username, intake_year, intake_label,
			                     group_label, created_by_import_run_id)
			 VALUES ($1, $2, nullif($3, ''), nullif($4, ''), $5, $6, nullif($7, ''), nullif($8, ''), $9)`,
			row.Name, row.Phone, row.Email, row.Tier, username, opts.IntakeYear, opts.IntakeLabel, row.Group, res.RunID,
		); err != nil {
			return fmt.Errorf("creating member: %w", err)
		}
		res.Created++
		return nil
	case err != nil:
		return fmt.Errorf("finding member: %w", err)
	}

	nameChanged := deref(name) != row.Name
	// A blank email or tier never wipes one we already have, so the two
	// versions of the sheet can be imported one after the other.
	emailChanged := row.Email != "" && deref(email) != row.Email
	tierChanged := row.Tier != "" && deref(tier) != row.Tier
	groupChanged := deref(group) != row.Group
	labelChanged := opts.IntakeLabel != "" && deref(label) != opts.IntakeLabel
	if !nameChanged && !emailChanged && !tierChanged && !groupChanged && !labelChanged {
		res.Unchanged++
		return nil
	}
	if _, err := tx.Exec(ctx,
		`UPDATE member SET name = $2, email = coalesce(nullif($3, ''), email),
		        tier_label = coalesce(nullif($4, ''), tier_label), group_label = nullif($5, ''),
		        intake_label = coalesce(nullif($6, ''), intake_label)
		 WHERE id = $1`,
		id, row.Name, row.Email, row.Tier, row.Group, opts.IntakeLabel,
	); err != nil {
		return fmt.Errorf("updating member: %w", err)
	}
	if nameChanged {
		if _, err := tx.Exec(ctx,
			`INSERT INTO audit_event (action, actor_kind, subject_kind, subject_id, member_id, details)
			 VALUES ('member.name_changed', 'system', 'member', $1::text, $1::uuid,
			         jsonb_build_object('importRunId', $2::bigint))`,
			id, res.RunID,
		); err != nil {
			return fmt.Errorf("auditing name change: %w", err)
		}
	}
	res.Updated++
	return nil
}

func recordProblems(ctx context.Context, tx pgx.Tx, runID int64, groups ...[]Problem) error {
	for _, problems := range groups {
		for _, p := range problems {
			if _, err := tx.Exec(ctx,
				`INSERT INTO import_row_error (import_run_id, sheet_row, sheet_column, error_code, message)
				 VALUES ($1, $2, $3, $4, $5)`,
				runID, p.Line, p.Column, p.Code, p.Hint,
			); err != nil {
				return fmt.Errorf("recording problem on line %d: %w", p.Line, err)
			}
		}
	}
	return nil
}

func auditImport(ctx context.Context, tx pgx.Tx, action string, runID int64) error {
	if _, err := tx.Exec(ctx,
		`INSERT INTO audit_event (action, actor_kind, subject_kind, subject_id)
		 VALUES ($1, 'system', 'import_run', $2)`,
		action, strconv.FormatInt(runID, 10),
	); err != nil {
		return fmt.Errorf("auditing %s: %w", action, err)
	}
	return nil
}

// Username words. Combined with two digits they give 30×30×90 = 81,000 names.
var (
	usernameAdjectives = []string{
		"Steady", "Bold", "Bright", "Calm", "Clever", "Golden", "Patient", "Quiet", "Rising", "Sharp",
		"Smart", "Swift", "Wise", "Brave", "Careful", "Eager", "Faithful", "Gentle", "Humble", "Keen",
		"Lively", "Loyal", "Noble", "Proud", "Ready", "Sincere", "Sunny", "True", "Vivid", "Warm",
	}
	usernameNouns = []string{
		"Kente", "Adinkra", "Baobab", "Cocoa", "Shea", "Volta", "Sankofa", "Gye Nyame", "Odum", "Kola",
		"Akoma", "Dwennimmen", "Nkyinkyim", "Fihankra", "Duafe", "Mmere", "Owia", "Nsoromma", "Asase", "Nyansa",
		"Ananse", "Talking Drum", "Fontomfrom", "Atumpan", "Calabash", "Palm", "Mango", "Plantain", "Weaver", "Hornbill",
	}
)

const usernameAttempts = 20

func uniqueUsername(ctx context.Context, tx pgx.Tx) (string, error) {
	for i := 0; i < usernameAttempts; i++ {
		adj, err := randInt(len(usernameAdjectives))
		if err != nil {
			return "", err
		}
		noun, err := randInt(len(usernameNouns))
		if err != nil {
			return "", err
		}
		num, err := randInt(90)
		if err != nil {
			return "", err
		}
		name := fmt.Sprintf("%s %s %d", usernameAdjectives[adj], usernameNouns[noun], 10+num)

		var taken bool
		if err := tx.QueryRow(ctx,
			`SELECT exists (SELECT 1 FROM member WHERE lower(username) = lower($1))`, name,
		).Scan(&taken); err != nil {
			return "", fmt.Errorf("checking username: %w", err)
		}
		if !taken {
			return name, nil
		}
	}
	return "", errors.New("could not find a free username")
}

func randInt(n int) (int, error) {
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0, fmt.Errorf("reading random source: %w", err)
	}
	return int(v.Int64()), nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
