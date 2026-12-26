package contributions

import (
	"context"
	"time"

	"github.com/1-Million-Club/one-million-backend/internal/api/appapi"
	"github.com/1-Million-Club/one-million-backend/internal/members"
)

func apiMonth(t time.Time) appapi.Month { return t.Format("2006-01") }

// GetDashboard returns everything Home shows.
func (h *Handlers) GetDashboard(ctx context.Context, _ appapi.GetDashboardRequestObject) (appapi.GetDashboardResponseObject, error) {
	id, err := memberID(ctx)
	if err != nil {
		return nil, err
	}
	d, err := h.svc.Dashboard(ctx, id)
	if err != nil {
		return nil, err
	}
	target := members.TargetToAPI(d.Target)
	out := appapi.GetDashboard200JSONResponse{
		TotalCounted:      ghs(d.Total.Counted()),
		PercentAchievedBp: d.AchievedBP(),
		SavingsTotal:      ghs(d.Total.Savings),
		InvestmentTotal:   ghs(d.Total.Investment),
		UnspecifiedTotal:  ghs(d.Total.Unspecified),
		StreakMonths:      d.Streak,
		Target:            &target,
		ThisMonth: appapi.MonthProgress{
			Month: apiMonth(d.ThisMonth.Month), Counted: ghs(d.ThisMonth.Counted()), Approved: ghs(d.ThisMonth.Approved), Ranked: &d.Ranked,
		},
		LastSixMonths:       make([]appapi.MonthTotals, len(d.LastSix)),
		NeedsAttention:      make([]appapi.Contribution, len(d.NeedsAttention)),
		UnreadNotifications: d.Unread,
	}
	if d.Share != nil {
		share := ghs(*d.Share)
		out.ThisMonth.MonthlyShare = &share
	}
	if bp, ok := d.PaceBP(); ok {
		out.ThisMonth.PacePercentBp = &bp
	}
	for i := range d.LastSix {
		m := &d.LastSix[i]
		out.LastSixMonths[i] = appapi.MonthTotals{
			Month: apiMonth(m.Month), Savings: ghs(m.Savings), Investment: ghs(m.Investment), Unspecified: ghs(m.Unspecified),
		}
	}
	for i := range d.NeedsAttention {
		out.NeedsAttention[i] = toAPI(&d.NeedsAttention[i])
	}
	return out, nil
}
