package learn

import (
	"context"

	"github.com/1-Million-Club/one-million-backend/internal/api/appapi"
	"github.com/1-Million-Club/one-million-backend/internal/identity"
)

// Handlers serve the Learn screens in api/app.yaml.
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

func toAPI(i *Item) (appapi.LearnItem, error) {
	out := appapi.LearnItem{
		Category: i.Category, Title: i.Title, Presenter: i.Presenter, Description: i.Description,
		YoutubeId: i.YouTubeID, DurationSeconds: i.DurationSeconds, PublishedAt: i.PublishedAt,
	}
	return out, out.Id.UnmarshalText([]byte(i.ID))
}

// ListLearnItems returns the catalogue.
func (h *Handlers) ListLearnItems(ctx context.Context, _ appapi.ListLearnItemsRequestObject) (appapi.ListLearnItemsResponseObject, error) {
	id, err := memberID(ctx)
	if err != nil {
		return nil, err
	}
	items, err := h.svc.List(ctx, id)
	if err != nil {
		return nil, err
	}
	out := appapi.ListLearnItems200JSONResponse{Items: make([]appapi.LearnItem, len(items))}
	for i := range items {
		if out.Items[i], err = toAPI(&items[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// GetLearnItem returns one video with its materials.
func (h *Handlers) GetLearnItem(ctx context.Context, req appapi.GetLearnItemRequestObject) (appapi.GetLearnItemResponseObject, error) {
	id, err := memberID(ctx)
	if err != nil {
		return nil, err
	}
	item, materials, err := h.svc.Get(ctx, id, req.LearnItemId.String())
	if err != nil {
		return nil, err
	}
	out := appapi.GetLearnItem200JSONResponse{Materials: make([]appapi.LearnMaterial, len(materials))}
	if out.Item, err = toAPI(&item); err != nil {
		return nil, err
	}
	for i := range materials {
		m := &materials[i]
		a := &out.Materials[i]
		a.Title, a.Kind, a.Url = m.Title, appapi.LearnMaterialKind(m.Kind), m.URL
		a.MimeType, a.SizeBytes, a.CreatedAt = m.MimeType, m.SizeBytes, m.CreatedAt
		if !m.ExpiresAt.IsZero() {
			a.UrlExpiresAt = &m.ExpiresAt
		}
		if err := a.Id.UnmarshalText([]byte(m.ID)); err != nil {
			return nil, err
		}
	}
	return out, nil
}
