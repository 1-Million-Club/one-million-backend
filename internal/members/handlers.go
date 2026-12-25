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
