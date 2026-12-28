package notify_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1-Million-Club/one-million-backend/internal/notify"
	"github.com/1-Million-Club/one-million-backend/internal/testdb"
)

type fakePush struct {
	sent []string // tokens
	fail map[string]error
}

func (f *fakePush) Send(_ context.Context, token string, _ notify.Push) error {
	if err := f.fail[token]; err != nil {
		return err
	}
	f.sent = append(f.sent, token)
	return nil
}

type fixture struct {
	t    *testing.T
	pool *pgxpool.Pool
	svc  *notify.Service
	push *fakePush
	now  time.Time
	seq  int
}

func setup(t *testing.T) *fixture {
	f := &fixture{t: t, pool: testdb.New(t), push: &fakePush{fail: map[string]error{}}, now: time.Date(2027, 3, 25, 9, 0, 0, 0, time.UTC)}
	var err error
	if f.svc, err = notify.NewService(notify.Options{DB: f.pool, Push: f.push, Now: func() time.Time { return f.now }}); err != nil {
		t.Fatal(err)
	}
	f.run(`INSERT INTO cohort (year, name, starts_on) VALUES (2027, '2027', '2027-01-01')`)
	return f
}

func (f *fixture) run(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.pool.Exec(context.Background(), sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

func scan[T any](f *fixture, sql string, args ...any) (v T) {
	f.t.Helper()
	if err := f.pool.QueryRow(context.Background(), sql, args...).Scan(&v); err != nil {
		f.t.Fatal(err)
	}
	return v
}

// member is claimed and active in 2027.
func (f *fixture) member() string {
	f.t.Helper()
	f.seq++
	id := scan[string](f, `INSERT INTO member (name, phone, username, intake_year, claimed_at) VALUES ('Test Member', $1, $2, 2027, now()) RETURNING id`,
		fmt.Sprintf("+23324%07d", f.seq), fmt.Sprintf("Steady Kente %d", f.seq))
	f.run(`INSERT INTO membership_period (member_id, cohort_id) SELECT $1, id FROM cohort`, id)
	return id
}

// phone signs the member in and registers a token.
func (f *fixture) phone(member, token string) int64 {
	f.t.Helper()
	s := scan[int64](f, `INSERT INTO member_session (member_id, created_at, expires_at) VALUES ($1, '2027-03-01', '2027-04-30') RETURNING id`, member)
	if err := f.svc.RegisterDevice(f.t.Context(), member, s, token, "android"); err != nil {
		f.t.Fatal(err)
	}
	return s
}

func (f *fixture) create(m notify.Message) (id string) {
	f.t.Helper()
	if err := pgx.BeginFunc(context.Background(), f.pool, func(tx pgx.Tx) error {
		_, err := f.svc.Create(context.Background(), tx, m)
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
	return scan[string](f, `SELECT id FROM notification WHERE member_id = $1 ORDER BY created_at DESC, id DESC LIMIT 1`, m.MemberID)
}

func board(member string, month time.Month) notify.Message {
	return notify.BoardFinal(member, time.Date(2027, month, 1, 0, 0, 0, 0, time.UTC), 4, "")
}

func (f *fixture) outcome(id string) string {
	f.t.Helper()
	return scan[string](f, `SELECT CASE WHEN sent_at IS NOT NULL THEN 'sent' ELSE coalesce(failure_reason, 'waiting') END FROM notification WHERE id = $1`, id)
}

func TestCreate(t *testing.T) {
	f := setup(t)
	m := f.member()
	jobs := func() int {
		return scan[int](f, `SELECT count(*) FROM river_job WHERE kind = 'push_send' AND queue = 'push'`)
	}

	errStop := errors.New("stop")
	if err := pgx.BeginFunc(t.Context(), f.pool, func(tx pgx.Tx) error {
		if n, err := f.svc.Create(t.Context(), tx, board(m, 1)); err != nil || n != 1 {
			t.Errorf("created %d, %v", n, err)
		}
		return errStop
	}); !errors.Is(err, errStop) {
		t.Fatal(err)
	}
	if jobs() != 0 || scan[int](f, `SELECT count(*) FROM notification`) != 0 {
		t.Error("a rolled-back message was kept")
	}
	f.create(board(m, 1))
	f.create(board(m, 1)) // the same board twice
	if n := jobs(); n != 1 {
		t.Errorf("%d jobs, want 1", n)
	}
}

func TestDeliver(t *testing.T) {
	f := setup(t)
	deliver := func(id string, last bool) error { return f.svc.Deliver(t.Context(), id, last) }

	t.Run("every signed-in phone, once", func(t *testing.T) {
		m, other := f.member(), f.member()
		f.phone(m, "a1")
		f.phone(m, "a2")
		out := f.phone(m, "a3")
		f.run(`UPDATE member_session SET revoked_at = now(), revoke_reason = 'logout' WHERE id = $1`, out)
		f.phone(other, "b1")
		id := f.create(board(m, 1))
		for range 2 {
			if err := deliver(id, false); err != nil {
				t.Fatal(err)
			}
		}
		if !slices.Equal(f.push.sent, []string{"a1", "a2"}) || f.outcome(id) != "sent" {
			t.Errorf("sent to %v, %s", f.push.sent, f.outcome(id))
		}
		if n, err := f.svc.DeleteOldDevices(t.Context()); err != nil || n != 1 {
			t.Errorf("deleted %d old tokens, %v; want 1", n, err)
		}
	})

	t.Run("a dead token is deleted", func(t *testing.T) {
		m := f.member()
		f.phone(m, "dead")
		f.push.fail["dead"] = notify.ErrDeadToken
		id := f.create(board(m, 1))
		if err := deliver(id, false); err != nil || f.outcome(id) != "no_device" {
			t.Errorf("%v, %s", err, f.outcome(id))
		}
		if n := scan[int](f, `SELECT count(*) FROM device_token WHERE token = 'dead'`); n != 0 {
			t.Error("the dead token is still there")
		}
	})

	t.Run("an outage is retried, then given up", func(t *testing.T) {
		m := f.member()
		f.phone(m, "down")
		f.push.fail["down"] = errors.New("push: HTTP 503")
		id := f.create(board(m, 1))
		if err := deliver(id, false); err == nil || f.outcome(id) != "waiting" {
			t.Errorf("first try: %v, %s", err, f.outcome(id))
		}
		if err := deliver(id, true); err != nil || f.outcome(id) != "unreachable" {
			t.Errorf("last try: %v, %s", err, f.outcome(id))
		}
	})

	t.Run("a switched-off push stays in the inbox", func(t *testing.T) {
		m := f.member()
		f.phone(m, "quiet")
		off := false
		if p, err := f.svc.SetPreferences(t.Context(), m, nil, &off); err != nil || p.Board || !p.Nudge {
			t.Fatalf("%+v, %v", p, err)
		}
		id := f.create(board(m, 1))
		if err := deliver(id, false); err != nil || f.outcome(id) != "switched_off" || slices.Contains(f.push.sent, "quiet") {
			t.Errorf("%v, %s", err, f.outcome(id))
		}
	})

	t.Run("a shared phone belongs to whoever signed in last", func(t *testing.T) {
		first, second := f.member(), f.member()
		f.phone(first, "shared")
		f.phone(second, "shared")
		id := f.create(board(first, 1))
		if err := deliver(id, false); err != nil || f.outcome(id) != "no_device" {
			t.Errorf("%v, %s", err, f.outcome(id))
		}
	})
}

func TestInbox(t *testing.T) {
	f := setup(t)
	m, other := f.member(), f.member()
	for i := time.January; i <= time.May; i++ {
		f.now = f.now.Add(time.Minute)
		f.create(board(m, i))
	}
	theirs := f.create(board(other, 1))

	var titles []string
	cursor := ""
	for {
		p, err := f.svc.List(t.Context(), m, cursor, 2, notify.Filter{})
		if err != nil || p.Unread != 5 {
			t.Fatalf("%+v, %v", p, err)
		}
		for _, n := range p.Items {
			titles = append(titles, n.Month.Format("Jan"))
		}
		if cursor = p.Next; cursor == "" {
			break
		}
	}
	if !slices.Equal(titles, []string{"May", "Apr", "Mar", "Feb", "Jan"}) {
		t.Errorf("order %v", titles)
	}

	p, _ := f.svc.List(t.Context(), m, "", 1, notify.Filter{})
	for range 2 {
		if err := f.svc.MarkRead(t.Context(), m, p.Items[0].ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.svc.MarkRead(t.Context(), m, theirs); !errors.Is(err, notify.ErrNotFound) {
		t.Errorf("reading someone else's: %v", err)
	}
	if p, err := f.svc.List(t.Context(), m, "", 1, notify.Filter{}); err != nil || p.Unread != 4 || p.Items[0].ReadAt == nil {
		t.Errorf("after reading: %+v, %v", p, err)
	}
	if _, err := f.svc.List(t.Context(), m, "nonsense", 1, notify.Filter{}); err == nil {
		t.Error("a bad cursor was accepted")
	}

	count := func(who string, filter notify.Filter) int {
		t.Helper()
		p, err := f.svc.List(t.Context(), who, "", 0, filter)
		if err != nil {
			t.Fatal(err)
		}
		return len(p.Items)
	}
	yes, no := true, false
	today, tomorrow := f.now, f.now.AddDate(0, 0, 1)
	for name, c := range map[string]struct {
		filter notify.Filter
		want   int
	}{
		"read": {notify.Filter{Read: &yes}, 1}, "unread": {notify.Filter{Read: &no}, 4},
		"today, both ends included": {notify.Filter{From: &today, To: &today}, 5}, "from tomorrow": {notify.Filter{From: &tomorrow}, 0},
	} {
		if got := count(m, c.filter); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}

	if err := f.svc.MarkAllRead(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	if mine, others := count(m, notify.Filter{Read: &no}), count(other, notify.Filter{Read: &no}); mine != 0 || others != 1 {
		t.Errorf("after reading all: %d of mine unread, %d of theirs", mine, others)
	}
}

func TestNudge(t *testing.T) {
	f := setup(t)
	add := func(m, on, status string) {
		f.run(`INSERT INTO contribution (member_id, type, amount_minor, contribution_date, status, source)
		       VALUES ($1, 'savings', 100, $2::date, $3, 'app')`, m, on, status)
	}
	idle, lastMonth, withdrawn := f.member(), f.member(), f.member()
	add(lastMonth, "2027-02-28", "approved")
	add(withdrawn, "2027-03-02", "withdrawn")
	logged, off, lapsed, unclaimed := f.member(), f.member(), f.member(), f.member()
	add(logged, "2027-03-01", "recorded")
	no := false
	if _, err := f.svc.SetPreferences(t.Context(), off, &no, nil); err != nil {
		t.Fatal(err)
	}
	f.run(`UPDATE membership_period SET status = 'ended', ended_at = now(), ended_actor_kind = 'system', ended_reason_code = 'left', ended_reason_label = 'Left'
	       WHERE member_id = $1`, lapsed)
	f.run(`UPDATE member SET claimed_at = NULL WHERE id = $1`, unclaimed)

	nine := f.now
	for _, step := range []struct {
		at   time.Time
		want int
	}{{nine.AddDate(0, 0, -1), 0}, {nine.Add(-time.Minute), 0}, {nine, 3}, {nine.Add(5 * time.Hour), 0}, {nine.AddDate(0, 0, 1), 0}} {
		f.now = step.at
		if n, err := f.svc.Nudge(t.Context()); err != nil || n != step.want {
			t.Errorf("at %s: nudged %d, %v; want %d", step.at, n, err, step.want)
		}
	}
	if n := scan[int](f, `SELECT count(*) FROM notification WHERE member_id = ANY($1::uuid[])`, []string{idle, lastMonth, withdrawn}); n != 3 {
		t.Errorf("%d of the right members were nudged, want 3", n)
	}
}
