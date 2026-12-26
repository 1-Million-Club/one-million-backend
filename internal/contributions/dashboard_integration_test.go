package contributions_test

import (
	"context"
	"testing"
	"time"

	"github.com/1-Million-Club/one-million-backend/internal/contributions"
	"github.com/1-Million-Club/one-million-backend/internal/members"
	"github.com/1-Million-Club/one-million-backend/internal/progress"
)

func date(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

// add inserts an entry in a given state, skipping review.
func (h harness) add(t *testing.T, member, kind string, amount int64, on time.Time, status string) string {
	t.Helper()
	var id string
	if err := h.pool.QueryRow(context.Background(),
		`INSERT INTO contribution (member_id, type, amount_minor, contribution_date, status, source)
		 VALUES ($1, $2, $3, $4, $5, 'app') RETURNING id`, member, kind, amount, on, status).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// activate puts a member in the 2027 cohort.
func (h harness) activate(t *testing.T, member string) {
	t.Helper()
	if _, err := h.pool.Exec(context.Background(),
		`INSERT INTO cohort (year, name, starts_on) VALUES (2027, '2027', '2027-01-01') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	if _, err := h.pool.Exec(context.Background(),
		`INSERT INTO membership_period (member_id, cohort_id) SELECT $1, id FROM cohort WHERE year = 2027`, member); err != nil {
		t.Fatal(err)
	}
}

// The numbers in docs/pace-examples.md. Change both together.
func TestDashboard_WorkedExamples(t *testing.T) {
	h := setup(t) // it's 15 March 2027
	targets := members.NewService(members.Options{DB: h.pool, Now: func() time.Time { return today.Add(10 * time.Hour) }})
	const none = -1

	examples := []struct {
		name     string
		target   time.Time
		entries  func(m string)
		total    int64
		achieved int
		share    int64
		pace     int
		streak   int
		ranked   bool
	}{
		{"Ama", date(2036, 12, 1), func(m string) {
			h.add(t, m, "savings", 833_334, date(2027, 1, 10), "approved")
			h.add(t, m, "investment", 1_000_000, date(2027, 2, 10), "approved")
			h.add(t, m, "savings", 500_000, date(2027, 3, 1), "approved")
			h.add(t, m, "savings", 500_000, date(2027, 3, 2), "recorded")
		}, 2_833_334, 283, 833_334, 11_999, 3, true},
		{"Kofi", date(2030, 12, 1), func(m string) {
			for i := time.January; i <= time.December; i++ {
				h.add(t, m, "savings", 500_000, date(2026, i, 15), "approved")
			}
			h.add(t, m, "savings", 2_000_000, date(2027, 1, 31), "approved")
			h.add(t, m, "savings", 2_000_000, date(2027, 2, 1), "approved")
		}, 10_000_000, 1_000, 1_958_334, 0, 14, true},
		{"Esi", date(2028, 6, 1), func(m string) {
			h.add(t, m, "savings", 5_000_000, date(2027, 1, 5), "approved")
			feb := h.add(t, m, "savings", 6_000_000, date(2027, 2, 5), "approved")
			h.add(t, m, "investment", 4_000_000, date(2027, 3, 5), "pending")
			if d, err := h.svc.Dashboard(t.Context(), m); err != nil || d.Streak != 3 {
				t.Errorf("before the withdrawal: streak %d, %v", d.Streak, err)
			}
			if _, err := h.svc.Withdraw(t.Context(), m, feb); err != nil {
				t.Fatal(err)
			}
		}, 9_000_000, 900, 5_555_556, 7_199, 1, true},
		{"Yaw", time.Time{}, func(m string) {
			h.add(t, m, "savings", 100_000, date(2027, 1, 5), "recorded")
			h.add(t, m, "savings", 200_000, date(2027, 3, 5), "recorded")
			if d, err := h.svc.Dashboard(t.Context(), m); err != nil || d.Streak != 1 {
				t.Errorf("before the late entry: streak %d, %v", d.Streak, err)
			}
			h.add(t, m, "savings", 150_000, date(2027, 2, 5), "recorded")
		}, 450_000, 45, none, none, 3, false},
		{"Abena", date(2027, 12, 1), func(m string) {
			h.add(t, m, "savings", 99_000_000, date(2026, 12, 15), "approved")
			h.add(t, m, "savings", 1_000_000, date(2027, 1, 5), "approved")
			h.add(t, m, "savings", 50_000, date(2027, 2, 5), "rejected")
		}, 100_000_000, 10_000, 83_334, 0, 0, false},
	}
	for _, x := range examples {
		t.Run(x.name, func(t *testing.T) {
			m := h.member(t)
			h.activate(t, m)
			x.entries(m)
			if !x.target.IsZero() {
				if _, err := targets.SetTarget(t.Context(), m, x.target); err != nil {
					t.Fatal(err)
				}
			}
			d, err := h.svc.Dashboard(t.Context(), m)
			if err != nil {
				t.Fatal(err)
			}
			share, pace := int64(none), none
			if d.Share != nil {
				share = *d.Share
			}
			if bp, ok := d.PaceBP(); ok {
				pace = bp
			}
			if d.Total.Counted() != x.total || d.AchievedBP() != x.achieved || share != x.share || pace != x.pace ||
				d.Streak != x.streak || d.Ranked != x.ranked {
				t.Errorf("total %d, achieved %d, share %d, pace %d, streak %d, ranked %v; want %d, %d, %d, %d, %d, %v",
					d.Total.Counted(), d.AchievedBP(), share, pace, d.Streak, d.Ranked,
					x.total, x.achieved, x.share, x.pace, x.streak, x.ranked)
			}
		})
	}
}

func TestDashboard(t *testing.T) {
	h := setup(t)

	t.Run("a new member sees zeros and six empty months", func(t *testing.T) {
		d, err := h.svc.Dashboard(t.Context(), h.member(t))
		if err != nil {
			t.Fatal(err)
		}
		if d.Total.Counted() != 0 || d.Streak != 0 || len(d.LastSix) != 6 || len(d.NeedsAttention) != 0 || d.Share != nil ||
			!d.LastSix[0].Month.Equal(date(2026, 10, 1)) || !d.LastSix[5].Month.Equal(date(2027, 3, 1)) {
			t.Errorf("got %+v", d)
		}
	})

	t.Run("the chart splits by type, and skips what doesn't count", func(t *testing.T) {
		m := h.member(t)
		h.add(t, m, "savings", 100, date(2027, 2, 1), "recorded")
		h.add(t, m, "investment", 250, date(2027, 2, 28), "pending")
		h.add(t, m, "savings", 9999, date(2027, 2, 3), "withdrawn")
		h.add(t, m, "savings", 40, date(2026, 9, 30), "approved") // before the chart, still in the total
		d, err := h.svc.Dashboard(t.Context(), m)
		if err != nil {
			t.Fatal(err)
		}
		if feb := d.LastSix[4]; feb.Savings != 100 || feb.Investment != 250 || feb.Approved != 0 {
			t.Errorf("february %+v", feb)
		}
		if d.Total.Counted() != 390 {
			t.Errorf("total %d", d.Total.Counted())
		}
	})

	t.Run("rejected entries need attention, with the reason, until resubmitted", func(t *testing.T) {
		m, admin := h.member(t), h.reviewer(t)
		c := h.pending(t, m, fields(700, 3))
		if _, err := h.svc.Reject(t.Context(), admin, c.ID, "unreadable", "Too dark"); err != nil {
			t.Fatal(err)
		}
		d, err := h.svc.Dashboard(t.Context(), m)
		if err != nil || len(d.NeedsAttention) != 1 || d.NeedsAttention[0].Rejection == nil || d.NeedsAttention[0].Rejection.Note != "Too dark" {
			t.Fatalf("got %+v %v", d.NeedsAttention, err)
		}
		if _, err := h.svc.Resubmit(t.Context(), m, c.ID, contributions.Submission{Fields: fields(700, 3)}); err != nil {
			t.Fatal(err)
		}
		if d, err = h.svc.Dashboard(t.Context(), m); err != nil || len(d.NeedsAttention) != 0 {
			t.Errorf("still there: %+v %v", d.NeedsAttention, err)
		}
	})

	t.Run("a lapsed member keeps a pace but isn't ranked", func(t *testing.T) {
		m := h.member(t)
		h.setTarget(t, m, "2036-12-01")
		d, err := h.svc.Dashboard(t.Context(), m)
		if err != nil || d.Share == nil || d.Ranked {
			t.Errorf("got %+v %v", d, err)
		}
	})

	t.Run("the new year's row fixes the share it already showed", func(t *testing.T) {
		m := h.member(t)
		h.activate(t, m)
		h.setTarget(t, m, "2030-12-01")
		h.add(t, m, "savings", 6_000_000, date(2026, 5, 5), "approved")
		before, err := h.svc.Dashboard(t.Context(), m)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []int{1, 0} { // the second run finds nothing to do
			if n, err := progress.OpenYear(t.Context(), h.pool, 2027, today); err != nil || n != want {
				t.Fatalf("opened %d, %v; want %d", n, err, want)
			}
		}
		// Moving the target doesn't touch this year's share.
		h.setTarget(t, m, "2028-01-01")
		after, err := h.svc.Dashboard(t.Context(), m)
		if err != nil || *before.Share != 1_958_334 || *after.Share != *before.Share {
			t.Errorf("share %d, then %d, %v", *before.Share, *after.Share, err)
		}
	})
}

func TestGet_LeaderboardImpact(t *testing.T) {
	h := setup(t)
	a, b := h.member(t), h.member(t)
	for _, m := range []string{a, b} {
		h.activate(t, m)
		h.setTarget(t, m, "2036-12-01")
	}
	if _, err := progress.OpenYear(t.Context(), h.pool, 2027, today); err != nil {
		t.Fatal(err)
	}
	h.add(t, a, "savings", 50_000, date(2027, 3, 1), "approved")
	recorded := h.add(t, b, "savings", 90_000, date(2027, 3, 2), "recorded")
	approved := h.add(t, b, "savings", 80_000, date(2027, 3, 3), "approved")

	c, err := h.svc.Get(t.Context(), b, approved)
	if err != nil || c.Impact == nil || c.Impact.Before != 2 || c.Impact.After != 1 {
		t.Errorf("approved: %+v, %v", c.Impact, err)
	}
	if c, err = h.svc.Get(t.Context(), b, recorded); err != nil || c.Impact != nil {
		t.Errorf("recorded: %+v, %v", c.Impact, err)
	}
}
