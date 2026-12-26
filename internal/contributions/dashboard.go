package contributions

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/1-Million-Club/one-million-backend/internal/members"
	"github.com/1-Million-Club/one-million-backend/internal/notify"
	"github.com/1-Million-Club/one-million-backend/internal/progress"
)

const (
	chartMonths  = 6
	maxAttention = 20
	basisPoints  = 10_000
)

// MonthSums is what a member put in during one month, by type. It counts
// recorded, pending and approved entries (DB-30).
type MonthSums struct {
	Month                            time.Time
	Savings, Investment, Unspecified int64
	Approved                         int64 // the approved part of the three above
}

// Counted is everything that counts for the member in the month.
func (m *MonthSums) Counted() int64 { return m.Savings + m.Investment + m.Unspecified }

// Dashboard is everything Home shows.
type Dashboard struct {
	Total     MonthSums // the whole membership; Month is zero
	Streak    int
	Target    members.Target
	ThisMonth MonthSums
	// Share is this year's monthly share, nil until a target month is set.
	Share          *int64
	Ranked         bool
	LastSix        []MonthSums // oldest first, ending with this month
	NeedsAttention []Contribution
	Unread         int // inbox messages
}

// AchievedBP is how much of the million is done, in basis points.
func (d *Dashboard) AchievedBP() int {
	return int(d.Total.Counted() * basisPoints / progress.TargetMinor)
}

// PaceBP is this month against the monthly share, in basis points. There's
// no pace without a share to measure against.
func (d *Dashboard) PaceBP() (bp int, ok bool) {
	if d.Share == nil || *d.Share == 0 {
		return 0, false
	}
	return int(d.ThisMonth.Counted() * basisPoints / *d.Share), true
}

// streak counts back month by month from the current one. A month still
// running doesn't break it.
func streak(byMonth map[time.Time]MonthSums, thisMonth time.Time) int {
	m := thisMonth
	if _, ok := byMonth[m]; !ok {
		m = m.AddDate(0, -1, 0)
	}
	n := 0
	for {
		if _, ok := byMonth[m]; !ok {
			return n
		}
		n++
		m = m.AddDate(0, -1, 0)
	}
}

// Dashboard works out Home from the member's entries. Nothing is stored
// except the year's share.
func (s *Service) Dashboard(ctx context.Context, memberID string) (Dashboard, error) {
	today := s.today()
	thisMonth := today.AddDate(0, 0, 1-today.Day())

	byMonth, err := s.monthSums(ctx, memberID)
	if err != nil {
		return Dashboard{}, err
	}
	var d Dashboard
	for _, m := range byMonth {
		d.Total.Savings += m.Savings
		d.Total.Investment += m.Investment
		d.Total.Unspecified += m.Unspecified
		d.Total.Approved += m.Approved
	}
	d.Streak = streak(byMonth, thisMonth)
	for i := chartMonths - 1; i >= 0; i-- {
		at := thisMonth.AddDate(0, -i, 0)
		m := byMonth[at]
		m.Month = at
		d.LastSix = append(d.LastSix, m)
	}
	d.ThisMonth = d.LastSix[chartMonths-1]

	if d.Target, err = members.LoadTarget(ctx, s.db, memberID, s.now()); err != nil {
		return Dashboard{}, err
	}
	if !d.Target.Month.IsZero() {
		if err := s.addShare(ctx, memberID, thisMonth, byMonth, &d); err != nil {
			return Dashboard{}, err
		}
	}

	rows, err := s.db.Query(ctx,
		selectContribution+` WHERE member_id = $1 AND status = 'rejected' ORDER BY status_changed_at DESC, id DESC LIMIT $2`,
		memberID, maxAttention)
	if err != nil {
		return Dashboard{}, err
	}
	if d.NeedsAttention, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Contribution, error) { return scanContribution(r) }); err != nil {
		return Dashboard{}, err
	}
	if d.Unread, err = notify.Unread(ctx, s.db, memberID); err != nil {
		return Dashboard{}, err
	}
	return d, s.decorate(ctx, d.NeedsAttention)
}

func (s *Service) monthSums(ctx context.Context, memberID string) (map[time.Time]MonthSums, error) {
	rows, err := s.db.Query(ctx,
		`SELECT date_trunc('month', contribution_date::timestamp)::date,
		        coalesce(sum(amount_minor) FILTER (WHERE type = 'savings'), 0)::bigint,
		        coalesce(sum(amount_minor) FILTER (WHERE type = 'investment'), 0)::bigint,
		        coalesce(sum(amount_minor) FILTER (WHERE type = 'unspecified'), 0)::bigint,
		        coalesce(sum(amount_minor) FILTER (WHERE status = 'approved'), 0)::bigint
		 FROM contribution WHERE member_id = $1 AND status IN ('recorded', 'pending', 'approved')
		 GROUP BY 1`, memberID)
	if err != nil {
		return nil, err
	}
	out := map[time.Time]MonthSums{}
	var m MonthSums
	_, err = pgx.ForEachRow(rows, []any{&m.Month, &m.Savings, &m.Investment, &m.Unspecified, &m.Approved}, func() error {
		out[m.Month] = m
		return nil
	})
	return out, err
}

// addShare fills in this year's share, and whether the member is ranked:
// active this year, still under the million, and not past the target month.
func (s *Service) addShare(ctx context.Context, memberID string, thisMonth time.Time, byMonth map[time.Time]MonthSums, d *Dashboard) error {
	year := thisMonth.Year()
	var (
		share  int64
		target time.Time
	)
	err := s.db.QueryRow(ctx,
		`SELECT monthly_share_minor, target_month_used FROM member_progress WHERE member_id = $1 AND year = $2`, memberID, year).
		Scan(&share, &target)
	if errors.Is(err, pgx.ErrNoRows) {
		// Early on 1 January, before the job has made the row. Same rule.
		var basis int64
		for at, m := range byMonth {
			if at.Year() < year {
				basis += m.Approved
			}
		}
		target = d.Target.Month
		share, err = progress.MonthlyShare(basis, year, target), nil
	}
	if err != nil {
		return err
	}
	d.Share = &share

	var active bool
	if err := s.db.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM membership_period p JOIN cohort c ON c.id = p.cohort_id
		 WHERE p.member_id = $1 AND c.year = $2 AND p.status = 'active')`, memberID, year).Scan(&active); err != nil {
		return err
	}
	d.Ranked = active && d.Total.Approved < progress.TargetMinor && !thisMonth.After(target)
	return nil
}
