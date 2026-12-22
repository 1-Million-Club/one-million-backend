package importer_test

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1-Million-Club/one-million-backend/internal/importer"
	"github.com/1-Million-Club/one-million-backend/internal/testdb"
)

func intQuery(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(testCtx(t), sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func copySheet(s *importer.Sheet) *importer.Sheet {
	c := *s
	c.Rows = append([]importer.Row(nil), s.Rows...)
	return &c
}

func TestImportBackfill(t *testing.T) {
	pool := testdb.New(t)
	sheet := readFixture(t)
	if _, err := importer.ImportMembers(testCtx(t), pool, sheet,
		importer.MemberOptions{FileSHA256: []byte{1}, IntakeYear: 2026}); err != nil {
		t.Fatal(err)
	}
	opts := importer.BackfillOptions{FileSHA256: []byte{2}, Year: 2026}

	t.Run("dry run creates nothing", func(t *testing.T) {
		dry := opts
		dry.DryRun = true
		res, err := importer.ImportBackfill(testCtx(t), pool, sheet, dry)
		if err != nil {
			t.Fatal(err)
		}
		if res.Created != 5 {
			t.Errorf("would create %d, want 5", res.Created)
		}
		if n := intQuery(t, pool, `SELECT count(*) FROM contribution`); n != 0 {
			t.Errorf("contributions after dry run = %d", n)
		}
	})

	t.Run("real run creates one approved entry per month with an amount", func(t *testing.T) {
		res, err := importer.ImportBackfill(testCtx(t), pool, sheet, opts)
		if err != nil {
			t.Fatal(err)
		}
		if res.Members != 4 || res.Created != 5 {
			t.Errorf("members %d created %d, want 4 and 5", res.Members, res.Created)
		}
		if n := intQuery(t, pool, `SELECT count(*) FROM contribution
			WHERE status = 'approved' AND source = 'backfill' AND extract(day from contribution_date) = 15`); n != 5 {
			t.Errorf("approved backfill entries on the 15th = %d, want 5", n)
		}
		if n := intQuery(t, pool, `SELECT count(*) FROM contribution_revision WHERE kind = 'backfilled'`); n != 5 {
			t.Errorf("revisions = %d, want 5", n)
		}
		total := intQuery(t, pool, `SELECT sum(amount_minor)::int FROM contribution i JOIN member m ON m.id = i.member_id
			WHERE m.phone = '+233240000001'`)
		if total != 300000 {
			t.Errorf("member one total = %d pesewas, want 300000 (GHS 3,000)", total)
		}
	})

	t.Run("same file again changes nothing", func(t *testing.T) {
		res, err := importer.ImportBackfill(testCtx(t), pool, sheet, opts)
		if err != nil {
			t.Fatal(err)
		}
		if res.Created != 0 || res.Updated != 0 || res.Voided != 0 || res.Unchanged != 5 {
			t.Errorf("rerun = %+v", res)
		}
	})

	t.Run("changed amount updates, blank month voids", func(t *testing.T) {
		changed := copySheet(sheet)
		one := changed.Rows[0]
		feb := int64(180000)
		one.Months[1] = &feb // Feb 1,500 -> 1,800
		one.Months[0] = nil  // Jan removed from the sheet
		changed.Rows[0] = one

		res, err := importer.ImportBackfill(testCtx(t), pool, changed, opts)
		if err != nil {
			t.Fatal(err)
		}
		if res.Updated != 1 || res.Voided != 1 {
			t.Errorf("updated %d voided %d, want 1 and 1", res.Updated, res.Voided)
		}
		if n := intQuery(t, pool, `SELECT count(*) FROM contribution WHERE status = 'voided'
			AND void_reason_code = 'removed_from_sheet' AND voided_actor_kind = 'system'`); n != 1 {
			t.Errorf("voided entries = %d, want 1", n)
		}
		if n := intQuery(t, pool, `SELECT count(*) FROM contribution_revision WHERE reason_code = 'sheet_changed'`); n != 1 {
			t.Errorf("sheet_changed revisions = %d, want 1", n)
		}

		// Putting January back can't revive a voided entry; it's flagged instead.
		res, err = importer.ImportBackfill(testCtx(t), pool, sheet, opts)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, w := range res.Warnings {
			if w.Code == importer.WarningMonthVoided {
				found = true
			}
		}
		if !found {
			t.Error("expected a month_voided_earlier warning")
		}
	})
}

func TestImportBackfill_UnknownMemberRefused(t *testing.T) {
	pool := testdb.New(t)
	sheet := readFixture(t) // members never imported

	res, err := importer.ImportBackfill(testCtx(t), pool, sheet,
		importer.BackfillOptions{FileSHA256: []byte{3}, Year: 2026})
	if err != nil {
		t.Fatal(err)
	}
	notFound := 0
	for _, p := range res.Refused {
		if p.Code == importer.ReasonMemberNotFound {
			notFound++
		}
	}
	if notFound != 4 || res.Created != 0 {
		t.Errorf("not found %d created %d, want 4 and 0", notFound, res.Created)
	}
}
