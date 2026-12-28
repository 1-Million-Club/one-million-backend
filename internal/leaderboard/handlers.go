package leaderboard

import (
	"context"
	"time"

	"github.com/1-Million-Club/one-million-backend/internal/api/appapi"
	"github.com/1-Million-Club/one-million-backend/internal/identity"
	"github.com/1-Million-Club/one-million-backend/internal/platform/httpx"
)

const monthLayout = "2006-01"

// Handlers serve the board in api/app.yaml.
type Handlers struct{ svc *Service }

// NewHandlers wraps a Service.
func NewHandlers(svc *Service) *Handlers { return &Handlers{svc: svc} }

// GetLeaderboard returns one month's board. It never carries an amount.
func (h *Handlers) GetLeaderboard(ctx context.Context, req appapi.GetLeaderboardRequestObject) (appapi.GetLeaderboardResponseObject, error) {
	p, ok := identity.PrincipalFrom(ctx)
	if !ok || p.Kind != identity.KindMember {
		return nil, identity.ErrUnauthorized
	}
	var month time.Time
	if req.Params.Month != nil {
		var err error
		if month, err = time.Parse(monthLayout, *req.Params.Month); err != nil {
			return nil, httpx.Validation("Use a month like 2027-03", httpx.FieldError{Field: "month", Code: "bad_format"})
		}
	}
	b, err := h.svc.Board(ctx, month)
	if err != nil {
		return nil, err
	}

	out := appapi.GetLeaderboard200JSONResponse{
		Month: b.Month.Format(monthLayout), State: appapi.Live, Entries: make([]appapi.LeaderboardEntry, len(b.Entries)),
	}
	if b.Locked {
		out.State = appapi.Locked
		if !b.LockedAt.IsZero() {
			out.LockedAt = &b.LockedAt
		}
	} else {
		out.LocksAt = &b.LocksAt
	}
	for i := range b.Entries {
		out.Entries[i] = entryToAPI(&b.Entries[i], p.MemberID)
		if out.Entries[i].IsMe {
			out.Me = &out.Entries[i]
		}
	}
	return out, nil
}

func entryToAPI(e *Entry, viewer string) appapi.LeaderboardEntry {
	out := appapi.LeaderboardEntry{
		Rank: e.Rank, Movement: appapi.LeaderboardEntryMovement(e.Movement), DisplayName: e.DisplayName,
		AvatarSeed: e.AvatarSeed, PacePercentBp: e.PaceBP, IsMe: e.MemberID == viewer,
	}
	if e.PreviousRank > 0 {
		out.PreviousRank = &e.PreviousRank
	}
	if e.Medal != "" {
		m := appapi.LeaderboardEntryMedal(e.Medal)
		out.Medal = &m
	}
	if name := e.Badge(); name != "" {
		b := appapi.RankBadge(name)
		out.Badge = &b
	}
	return out
}
