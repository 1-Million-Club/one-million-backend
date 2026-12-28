package members

import (
	"context"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/1-Million-Club/one-million-backend/internal/api/appapi"
	"github.com/1-Million-Club/one-million-backend/internal/identity"
	"github.com/1-Million-Club/one-million-backend/internal/platform/httpx"
)

const monthLayout = "2006-01"

// Handlers serve the member's own settings in api/app.yaml.
type Handlers struct{ svc *Service }

// NewHandlers wraps a Service.
func NewHandlers(svc *Service) *Handlers { return &Handlers{svc: svc} }

func memberID(ctx context.Context) (string, error) {
	p, ok := identity.PrincipalFrom(ctx)
	if !ok || p.Kind != identity.KindMember {
		return "", identity.ErrUnauthorized
	}
	return p.MemberID, nil
}

// TargetToAPI is the target as the app API shows it.
func TargetToAPI(t Target) appapi.Target {
	out := appapi.Target{TargetAmount: appapi.Money{AmountMinor: TargetMinor, Currency: appapi.GHS}}
	if !t.Month.IsZero() {
		m := t.Month.Format(monthLayout)
		out.TargetMonth = &m
	}
	if !t.CanChangeFrom.IsZero() {
		out.CanChangeFrom = &openapi_types.Date{Time: t.CanChangeFrom}
	}
	return out
}

// GetTarget returns the member's target.
func (h *Handlers) GetTarget(ctx context.Context, _ appapi.GetTargetRequestObject) (appapi.GetTargetResponseObject, error) {
	id, err := memberID(ctx)
	if err != nil {
		return nil, err
	}
	t, err := h.svc.GetTarget(ctx, id)
	if err != nil {
		return nil, err
	}
	return appapi.GetTarget200JSONResponse(TargetToAPI(t)), nil
}

// SetTarget sets or changes the target month.
func (h *Handlers) SetTarget(ctx context.Context, req appapi.SetTargetRequestObject) (appapi.SetTargetResponseObject, error) {
	id, err := memberID(ctx)
	if err != nil {
		return nil, err
	}
	month, err := time.Parse(monthLayout, req.Body.TargetMonth)
	if err != nil {
		return nil, httpx.Validation("Use a month like 2031-06", httpx.FieldError{Field: fieldTargetMonth, Code: "bad_format"})
	}
	t, err := h.svc.SetTarget(ctx, id, month)
	if err != nil {
		return nil, err
	}
	return appapi.SetTarget200JSONResponse(TargetToAPI(t)), nil
}

func profileToAPI(p *Profile) (appapi.Me, error) {
	out := appapi.Me{
		MemberCode: p.Code, Phone: p.Phone, Username: p.Username, DisplayName: DisplayName(p.Name, p.Username, p.ShowRealName),
		ShowRealName: p.ShowRealName, AvatarSeed: p.AvatarSeed, CohortYear: p.CohortYear, IntakeLabel: p.IntakeLabel, IsActive: &p.Active,
	}
	if p.TargetMonth != nil {
		m := p.TargetMonth.Format(monthLayout)
		out.TargetMonth = &m
	}
	return out, out.Id.UnmarshalText([]byte(p.ID))
}

// GetMe returns the signed-in member.
func (h *Handlers) GetMe(ctx context.Context, _ appapi.GetMeRequestObject) (appapi.GetMeResponseObject, error) {
	id, err := memberID(ctx)
	if err != nil {
		return nil, err
	}
	p, err := h.svc.Profile(ctx, id)
	if err != nil {
		return nil, err
	}
	out, err := profileToAPI(&p)
	return appapi.GetMe200JSONResponse(out), err
}

// UpdateMe changes the username or the name display.
func (h *Handlers) UpdateMe(ctx context.Context, req appapi.UpdateMeRequestObject) (appapi.UpdateMeResponseObject, error) {
	id, err := memberID(ctx)
	if err != nil {
		return nil, err
	}
	p, err := h.svc.UpdateProfile(ctx, id, req.Body.Username, req.Body.ShowRealName)
	if err != nil {
		return nil, err
	}
	out, err := profileToAPI(&p)
	return appapi.UpdateMe200JSONResponse(out), err
}

// ShuffleAvatar picks a new random avatar.
func (h *Handlers) ShuffleAvatar(ctx context.Context, _ appapi.ShuffleAvatarRequestObject) (appapi.ShuffleAvatarResponseObject, error) {
	id, err := memberID(ctx)
	if err != nil {
		return nil, err
	}
	seed, err := h.svc.ShuffleAvatar(ctx, id)
	if err != nil {
		return nil, err
	}
	return appapi.ShuffleAvatar200JSONResponse{AvatarSeed: seed}, nil
}
