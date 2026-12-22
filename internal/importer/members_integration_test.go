package importer_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/1-Million-Club/one-million-backend/internal/importer"
	"github.com/1-Million-Club/one-million-backend/internal/testdb"
)

func testCtx(t *testing.T) context.Context {
	t.Helper()
	c, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return c
}

func TestImportMembers(t *testing.T) {
	pool := testdb.New(t)
	q := func(sql string, args ...any) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(testCtx(t), sql, args...).Scan(&n); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return n
	}
	sheet := readFixture(t)
	opts := importer.MemberOptions{FileSHA256: []byte{1}, IntakeYear: 2026}

	t.Run("dry run changes no members but records the run", func(t *testing.T) {
		dry := opts
		dry.DryRun = true
		res, err := importer.ImportMembers(testCtx(t), pool, sheet, dry)
		if err != nil {
			t.Fatal(err)
		}
		if res.Created != 4 || len(res.Refused) != 5 {
			t.Errorf("dry run result = created %d refused %d, want 4 and 5", res.Created, len(res.Refused))
		}
		if n := q(`SELECT count(*) FROM member`); n != 0 {
			t.Errorf("members after dry run = %d, want 0", n)
		}
		if n := q(`SELECT count(*) FROM import_row_error WHERE import_run_id = $1`, res.RunID); n != 8 {
			t.Errorf("problems recorded = %d, want 8 (5 refused + 3 warnings)", n)
		}
		if n := q(`SELECT count(*) FROM import_run WHERE id = $1 AND is_dry_run AND finished_at IS NOT NULL`, res.RunID); n != 1 {
			t.Error("dry run not recorded as finished")
		}
	})

	t.Run("real run creates members, no memberships", func(t *testing.T) {
		res, err := importer.ImportMembers(testCtx(t), pool, sheet, opts)
		if err != nil {
			t.Fatal(err)
		}
		if res.Created != 4 || res.Updated != 0 {
			t.Errorf("created %d updated %d, want 4 and 0", res.Created, res.Updated)
		}
		if n := q(`SELECT count(*) FROM member WHERE intake_year = 2026 AND created_by_import_run_id = $1`, res.RunID); n != 4 {
			t.Errorf("members = %d, want 4", n)
		}
		if n := q(`SELECT count(*) FROM membership_period`); n != 0 {
			t.Errorf("memberships = %d, want 0 (2027 comes from a separate list)", n)
		}
		if n := q(`SELECT count(*) FROM member WHERE phone = '+233240000001' AND email = 'one@example.com' AND group_label = 'AUREUS'`); n != 1 {
			t.Error("member one not stored as cleaned")
		}
		if n := q(`SELECT count(*) FROM member WHERE email = 'shared@example.com'`); n != 2 {
			t.Errorf("shared email members = %d, want 2", n)
		}
		if n := q(`SELECT count(DISTINCT lower(username)) FROM member`); n != 4 {
			t.Errorf("distinct usernames = %d, want 4", n)
		}
	})

	t.Run("same file again changes nothing", func(t *testing.T) {
		res, err := importer.ImportMembers(testCtx(t), pool, sheet, opts)
		if err != nil {
			t.Fatal(err)
		}
		if res.Created != 0 || res.Updated != 0 || res.Unchanged != 4 {
			t.Errorf("rerun created %d updated %d unchanged %d, want 0/0/4", res.Created, res.Updated, res.Unchanged)
		}
	})

	t.Run("a corrected name updates and is audited", func(t *testing.T) {
		fixed := *sheet
		fixed.Rows = append([]importer.Row(nil), sheet.Rows...)
		fixed.Rows[0].Name = "Test Member One Corrected"
		fixed.Rows[0].Email = "" // blank email must not wipe the stored one

		res, err := importer.ImportMembers(testCtx(t), pool, &fixed, opts)
		if err != nil {
			t.Fatal(err)
		}
		if res.Updated != 1 {
			t.Errorf("updated = %d, want 1", res.Updated)
		}
		if n := q(`SELECT count(*) FROM member WHERE name = 'Test Member One Corrected' AND email = 'one@example.com'`); n != 1 {
			t.Error("name not updated or email wiped")
		}
		if n := q(`SELECT count(*) FROM audit_event WHERE action = 'member.name_changed'`); n != 1 {
			t.Errorf("name change audits = %d, want 1", n)
		}
	})

	t.Run("stored problems hold no raw values", func(t *testing.T) {
		if n := q(`SELECT count(*) FROM import_row_error WHERE message LIKE '%12345%' OR message LIKE '%example.com%' OR message LIKE '%Test Member%'`); n != 0 {
			t.Errorf("%d stored problems leak raw values", n)
		}
	})
}

func TestImportMembers_BothSheetVersionsComplementEachOther(t *testing.T) {
	pool := testdb.New(t)
	opts := importer.MemberOptions{FileSHA256: []byte{1}, IntakeYear: 2026}

	emailSheet := readFixture(t)
	if _, err := importer.ImportMembers(testCtx(t), pool, emailSheet, opts); err != nil {
		t.Fatal(err)
	}

	f, err := os.Open("testdata/sheet_tier.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	tierSheet, err := importer.ReadSheet(f)
	if err != nil {
		t.Fatal(err)
	}
	res, err := importer.ImportMembers(testCtx(t), pool, tierSheet, opts)
	if err != nil {
		t.Fatal(err)
	}
	if res.Created != 1 || res.Updated != 1 {
		t.Errorf("tier run created %d updated %d, want 1 and 1", res.Created, res.Updated)
	}

	var email, tier string
	if err := pool.QueryRow(testCtx(t),
		`SELECT email, tier_label FROM member WHERE phone = '+233240000001'`).Scan(&email, &tier); err != nil {
		t.Fatal(err)
	}
	if email != "one@example.com" || tier != "GHS 1,000 – 2,499" {
		t.Errorf("member one has email %q tier %q; want both kept", email, tier)
	}
}

func TestImportMembers_IntakeLabel(t *testing.T) {
	pool := testdb.New(t)
	sheet := readFixture(t)
	base := importer.MemberOptions{FileSHA256: []byte{1}, IntakeYear: 2026}
	if _, err := importer.ImportMembers(testCtx(t), pool, sheet, base); err != nil {
		t.Fatal(err)
	}

	labelled := base
	labelled.IntakeLabel = "Cohort 1"
	res, err := importer.ImportMembers(testCtx(t), pool, sheet, labelled)
	if err != nil {
		t.Fatal(err)
	}
	if res.Updated != 4 {
		t.Errorf("updated = %d, want 4 (label added to existing members)", res.Updated)
	}

	// A later run without a label keeps it.
	if _, err := importer.ImportMembers(testCtx(t), pool, sheet, base); err != nil {
		t.Fatal(err)
	}
	if n := intQuery(t, pool, `SELECT count(*) FROM member WHERE intake_label = 'Cohort 1'`); n != 4 {
		t.Errorf("labelled members = %d, want 4", n)
	}
}
