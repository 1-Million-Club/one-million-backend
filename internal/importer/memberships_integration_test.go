package importer_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/1-Million-Club/one-million-backend/internal/importer"
	"github.com/1-Million-Club/one-million-backend/internal/testdb"
)

func TestImportMemberships(t *testing.T) {
	pool := testdb.New(t)
	if _, err := importer.ImportMembers(testCtx(t), pool, readFixture(t), importer.MemberOptions{FileSHA256: []byte{1}, IntakeYear: 2026}); err != nil {
		t.Fatal(err)
	}
	active := func() (n int) {
		if err := pool.QueryRow(testCtx(t),
			`SELECT count(*) FROM membership_period p JOIN cohort c ON c.id = p.cohort_id WHERE c.year = 2027 AND p.status = 'active'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	// One member, the same again, a stranger, a bad number and a gap.
	list, err := importer.ReadList(strings.NewReader("Name,Phone Number\nA,0240000001\nA,+233240000001\nB,0249999999\nC,12\nD,\n,\n"))
	if err != nil {
		t.Fatal(err)
	}
	opts := importer.MembershipOptions{FileSHA256: []byte{2}, Year: 2027}

	for _, step := range []struct {
		name                       string
		dry                        bool
		created, unchanged, active int
	}{{"dry run", true, 1, 0, 0}, {"real run", false, 1, 0, 1}, {"again", false, 0, 1, 1}} {
		opts.DryRun = step.dry
		res, err := importer.ImportMemberships(testCtx(t), pool, list, opts)
		if err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if res.Created != step.created || res.Unchanged != step.unchanged || active() != step.active || len(res.Refused) != 4 || res.Read != 5 {
			t.Errorf("%s: %+v, %d active", step.name, res, active())
		}
		for _, p := range res.Refused {
			if strings.Contains(p.Hint, "9999999") {
				t.Errorf("%s: a phone isn't masked: %q", step.name, p.Hint)
			}
		}
	}

	if _, err := pool.Exec(testCtx(t),
		`UPDATE membership_period SET status = 'ended', ended_at = now(), ended_actor_kind = 'system', ended_reason_code = 'left', ended_reason_label = 'Left'`); err != nil {
		t.Fatal(err)
	}
	if _, err := importer.ImportMemberships(testCtx(t), pool, list, opts); err != nil || active() != 0 {
		t.Errorf("an ended membership came back: %d active, %v", active(), err)
	}
	if _, err := importer.ReadList(strings.NewReader("NAME,MOBILE\nA,0240000001\n")); !errors.Is(err, importer.ErrBadHeader) {
		t.Errorf("a list with no phone column: %v", err)
	}
}
