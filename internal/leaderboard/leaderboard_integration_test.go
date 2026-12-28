package leaderboard_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/1-Million-Club/one-million-backend/internal/leaderboard"
	"github.com/1-Million-Club/one-million-backend/internal/notify"
	"github.com/1-Million-Club/one-million-backend/internal/testdb"
)

func date(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

type fixture struct {
	t     *testing.T
	svc   *leaderboard.Service
	inbox *notify.Service
	now   time.Time
	ids   map[string]string
	run   func(sql string, args ...any)
	one   func(sql string, args ...any) string
}

func setup(t *testing.T) *fixture {
	pool := testdb.New(t)
	f := &fixture{t: t, now: date(2027, 3, 15), ids: map[string]string{}}
	f.svc = leaderboard.NewService(pool, func() time.Time { return f.now })
	var err error
	if f.inbox, err = notify.NewService(notify.Options{DB: pool, Now: func() time.Time { return f.now }}); err != nil {
		t.Fatal(err)
	}
	f.run = func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	f.one = func(sql string, args ...any) (s string) {
		t.Helper()
		if err := pool.QueryRow(context.Background(), sql, args...).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	f.run(`INSERT INTO cohort (year, name, starts_on) VALUES (2027, '2027', '2027-01-01')`)
	return f
}

// member adds a member of 2027 whose monthly share is GHS 1,000, so GHS 10
// is one percent of pace.
func (f *fixture) member(name string) {
	f.t.Helper()
	id := f.one(`INSERT INTO member (name, phone, username, intake_year, target_month) VALUES ($1, $2, $3, 2027, '2036-12-01') RETURNING id`,
		name+" Test Member", fmt.Sprintf("+23324%07d", len(f.ids)+1), "User "+name)
	f.ids[name] = id
	f.run(`INSERT INTO membership_period (member_id, cohort_id) SELECT $1, id FROM cohort`, id)
	f.run(`INSERT INTO member_progress (member_id, year, monthly_share_minor, share_basis_minor, target_month_used)
	       VALUES ($1, 2027, 100000, 0, '2036-12-01')`, id)
}

func (f *fixture) add(name string, cedis int64, on time.Time, status string) {
	f.t.Helper()
	f.run(`INSERT INTO contribution (member_id, type, amount_minor, contribution_date, status, source)
	       VALUES ($1, 'savings', $2, $3, $4, 'app')`, f.ids[name], cedis*100, on, status)
}

func (f *fixture) board(month time.Time) (leaderboard.Board, map[string]leaderboard.Entry) {
	f.t.Helper()
	b, err := f.svc.Board(f.t.Context(), month)
	if err != nil {
		f.t.Fatal(err)
	}
	byName := map[string]leaderboard.Entry{}
	for _, e := range b.Entries {
		for name, id := range f.ids {
			if id == e.MemberID {
				byName[name] = e
			}
		}
	}
	return b, byName
}

func (f *fixture) lock(want int) {
	f.t.Helper()
	if n, err := f.svc.Lock(f.t.Context(), f.inbox); err != nil || n != want {
		f.t.Fatalf("locked %d, %v; want %d", n, err, want)
	}
}

func TestBoard_WhoIsRanked(t *testing.T) {
	f := setup(t)
	for _, n := range []string{"Ama", "Kofi", "Esi", "Lapsed", "Reached", "Past", "NoTarget"} {
		f.member(n)
		f.add(n, 500, date(2027, 3, 1), "approved")
	}
	f.add("Ama", 700, date(2027, 3, 31), "approved")
	f.add("Ama", 900, date(2027, 2, 28), "approved") // another month
	for _, status := range []string{"recorded", "pending", "rejected"} {
		f.add("Kofi", 5000, date(2027, 3, 2), status)
	}
	f.run(`UPDATE membership_period SET status = 'ended', ended_at = now(), ended_actor_kind = 'system', ended_reason_code = 'left', ended_reason_label = 'Left'
	       WHERE member_id = $1`, f.ids["Lapsed"])
	f.run(`UPDATE member_progress SET reached_at = '2027-03-10' WHERE member_id = $1`, f.ids["Reached"])
	past := f.one(`INSERT INTO member (name, phone, username, intake_year) VALUES ('Past Two', '+233249000001', 'Past Two', 2026) RETURNING id`)
	f.ids["Past"] = past
	f.run(`INSERT INTO membership_period (member_id, cohort_id) SELECT $1, id FROM cohort`, past)
	f.run(`INSERT INTO member_progress (member_id, year, monthly_share_minor, share_basis_minor, target_month_used)
	       VALUES ($1, 2027, 100000, 0, '2027-02-01')`, past)
	f.ids["NoTarget"] = f.one(`INSERT INTO member (name, phone, username, intake_year) VALUES ('No Target', '+233249000002', 'No Target', 2026) RETURNING id`)
	f.run(`INSERT INTO membership_period (member_id, cohort_id) SELECT $1, id FROM cohort`, f.ids["NoTarget"])

	b, got := f.board(time.Time{})
	for _, out := range []string{"Lapsed", "Reached", "Past", "NoTarget"} {
		if _, ok := got[out]; ok {
			t.Errorf("%s is on the board", out)
		}
	}
	if b.Locked || !b.LocksAt.Equal(date(2027, 4, 5)) {
		t.Errorf("locked %v, locks at %v", b.Locked, b.LocksAt)
	}
	// Kofi and Esi tie, and Kofi's unapproved entries don't help.
	if a, k, e := got["Ama"], got["Kofi"], got["Esi"]; a.Rank != 1 || a.PaceBP != 12_000 || k.Rank != 2 || k.PaceBP != 5_000 || e.Rank != 2 || a.Medal != "" {
		t.Errorf("Ama %+v, Kofi %+v, Esi %+v", a, k, e)
	}

	f.run(`UPDATE member SET show_real_name = true WHERE id = $1`, f.ids["Ama"])
	if _, got = f.board(time.Time{}); got["Ama"].DisplayName != "Ama M." || got["Kofi"].DisplayName != "User Kofi" {
		t.Errorf("names %q and %q", got["Ama"].DisplayName, got["Kofi"].DisplayName)
	}
}

func TestLock(t *testing.T) {
	f := setup(t)
	for i, n := range []string{"Ama", "Kofi", "Esi", "Yaw", "Abena"} {
		f.member(n)
		if n != "Abena" { // Abena puts nothing in
			f.add(n, int64(1000-100*i), date(2027, 1, 10), "approved")
		}
	}
	jan, feb := date(2027, 1, 1), date(2027, 2, 1)

	f.now = date(2027, 2, 5).Add(-time.Second)
	f.lock(0)
	// Before the lock, January is still live and February compares with it.
	f.add("Kofi", 100, date(2027, 2, 1), "approved")
	if b, got := f.board(jan); b.Locked || got["Ama"].Rank != 1 {
		t.Errorf("January before the lock: %+v", b)
	}
	if _, got := f.board(feb); got["Kofi"].Movement != leaderboard.Up || got["Kofi"].PreviousRank != 2 {
		t.Errorf("Kofi in February: %+v", got["Kofi"])
	}

	f.now = date(2027, 2, 5)
	f.lock(5)
	f.lock(0) // running again changes nothing
	b, got := f.board(jan)
	if !b.Locked || !b.LockedAt.Equal(f.now) {
		t.Fatalf("January: locked %v at %v", b.Locked, b.LockedAt)
	}
	for name, medal := range map[string]string{"Ama": "gold", "Kofi": "silver", "Esi": "bronze", "Yaw": "", "Abena": ""} {
		if got[name].Medal != medal || got[name].Movement != leaderboard.New {
			t.Errorf("%s: %+v, want medal %q", name, got[name], medal)
		}
	}

	for name, want := range map[string]string{"Ama": "You won gold in January.", "Yaw": "You finished #4 in January."} {
		p, err := f.inbox.List(t.Context(), f.ids[name], "", 0, notify.Filter{})
		if err != nil || len(p.Items) != 1 || p.Items[0].Body != want || !p.Items[0].Month.Equal(jan) {
			t.Errorf("%s's inbox: %+v, %v", name, p.Items, err)
		}
	}

	// A late approval counts for the member, but not on the locked board.
	f.add("Yaw", 9000, date(2027, 1, 31), "approved")
	if _, got = f.board(jan); got["Yaw"].Rank != 4 || got["Yaw"].PaceBP != 7_000 {
		t.Errorf("the locked month changed: %+v", got["Yaw"])
	}
	if _, got = f.board(feb); got["Kofi"].Movement != leaderboard.Up || got["Ama"].Movement != leaderboard.Down || got["Ama"].Rank != 2 {
		t.Errorf("February: Kofi %+v, Ama %+v", got["Kofi"], got["Ama"])
	}

	if _, err := f.svc.Board(t.Context(), date(2027, 3, 1)); err == nil {
		t.Error("a future month has a board")
	}
	if b, _ := f.board(date(2026, 5, 1)); !b.Locked || len(b.Entries) != 0 {
		t.Errorf("a month before the club had boards: %+v", b)
	}
}

func TestImpact(t *testing.T) {
	f := setup(t)
	for n, cedis := range map[string]int64{"Ama": 900, "Kofi": 700, "Esi": 200} {
		f.member(n)
		f.add(n, cedis, date(2027, 3, 1), "approved")
	}
	f.add("Esi", 600, date(2027, 3, 2), "approved") // third to second
	got, err := f.svc.Impact(t.Context(), f.ids["Esi"], date(2027, 3, 2), 60_000)
	if err != nil || got == nil || got.Before != 3 || got.After != 2 || got.Badge != "winged" || !got.Month.Equal(date(2027, 3, 1)) {
		t.Errorf("got %+v, %v", got, err)
	}
	f.now = date(2027, 4, 5)
	if got, err := f.svc.Impact(t.Context(), f.ids["Esi"], date(2027, 3, 2), 60_000); err != nil || got != nil {
		t.Errorf("after the lock: %+v, %v", got, err)
	}
}

// A thousand members with a year of entries. The target is 50 ms; the limit
// here is loose because CI is slow and runs with the race detector.
func TestBoard_ThousandMembers(t *testing.T) {
	f := setup(t)
	f.run(`INSERT INTO member (name, phone, username, intake_year, target_month)
	       SELECT 'Test Member', '+23320' || lpad(i::text, 7, '0'), 'Member ' || i, 2027, '2036-12-01' FROM generate_series(1, 1000) i`)
	f.run(`INSERT INTO membership_period (member_id, cohort_id) SELECT m.id, c.id FROM member m, cohort c`)
	f.run(`INSERT INTO member_progress (member_id, year, monthly_share_minor, share_basis_minor, target_month_used)
	       SELECT id, 2027, 833334, 0, '2036-12-01' FROM member`)
	f.run(`INSERT INTO contribution (member_id, type, amount_minor, contribution_date, status, source)
	       SELECT m.id, 'savings', 1000 + (random() * 900000)::int, date '2026-04-01' + 15 * i, 'approved', 'app'
	       FROM member m, generate_series(0, 23) i`)
	f.run(`ANALYZE`)
	f.board(time.Time{})
	best := time.Hour
	for range 5 {
		start := time.Now()
		if b, _ := f.svc.Board(t.Context(), time.Time{}); len(b.Entries) != 1000 {
			t.Fatalf("%d entries", len(b.Entries))
		}
		best = min(best, time.Since(start))
	}
	t.Logf("best of 5: %s", best)
	if best > 500*time.Millisecond {
		t.Errorf("took %s", best)
	}
}
