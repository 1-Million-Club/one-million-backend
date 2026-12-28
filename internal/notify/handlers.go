package notify

import (
	"context"

	"github.com/1-Million-Club/one-million-backend/internal/api/appapi"
	"github.com/1-Million-Club/one-million-backend/internal/identity"
)

// Handlers serve the inbox and push settings in api/app.yaml.
type Handlers struct{ svc *Service }

// NewHandlers wraps a Service.
func NewHandlers(svc *Service) *Handlers { return &Handlers{svc: svc} }

func principal(ctx context.Context) (identity.Principal, error) {
	p, ok := identity.PrincipalFrom(ctx)
	if !ok || p.Kind != identity.KindMember {
		return identity.Principal{}, identity.ErrUnauthorized
	}
	return p, nil
}

// ListNotifications pages through the inbox.
func (h *Handlers) ListNotifications(ctx context.Context, req appapi.ListNotificationsRequestObject) (appapi.ListNotificationsResponseObject, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	var cursor string
	var limit int
	if req.Params.Cursor != nil {
		cursor = *req.Params.Cursor
	}
	if req.Params.Limit != nil {
		limit = *req.Params.Limit
	}
	var f Filter
	if req.Params.Status != nil {
		read := *req.Params.Status == appapi.Read
		f.Read = &read
	}
	if req.Params.From != nil {
		f.From = &req.Params.From.Time
	}
	if req.Params.To != nil {
		f.To = &req.Params.To.Time
	}
	page, err := h.svc.List(ctx, p.MemberID, cursor, limit, f)
	if err != nil {
		return nil, err
	}
	out := appapi.ListNotifications200JSONResponse{Items: make([]appapi.Notification, len(page.Items)), UnreadCount: page.Unread}
	if page.Next != "" {
		out.NextCursor = &page.Next
	}
	for i := range page.Items {
		if out.Items[i], err = toAPI(&page.Items[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func toAPI(n *Notification) (appapi.Notification, error) {
	out := appapi.Notification{
		Type: appapi.NotificationType(n.Type), Title: n.Title, Body: n.Body, CreatedAt: n.CreatedAt, ReadAt: n.ReadAt,
	}
	if n.Month != nil {
		m := n.Month.Format(monthLayout)
		out.LeaderboardMonth = &m
	}
	if n.ContributionID != nil {
		var id appapi.ContributionId
		if err := id.UnmarshalText([]byte(*n.ContributionID)); err != nil {
			return out, err
		}
		out.ContributionId = &id
	}
	return out, out.Id.UnmarshalText([]byte(n.ID))
}

// ReadNotification marks one message read.
func (h *Handlers) ReadNotification(ctx context.Context, req appapi.ReadNotificationRequestObject) (appapi.ReadNotificationResponseObject, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.svc.MarkRead(ctx, p.MemberID, req.NotificationId.String()); err != nil {
		return nil, err
	}
	return appapi.ReadNotification204Response{}, nil
}

// ReadAllNotifications marks the whole inbox read.
func (h *Handlers) ReadAllNotifications(ctx context.Context, _ appapi.ReadAllNotificationsRequestObject) (appapi.ReadAllNotificationsResponseObject, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.svc.MarkAllRead(ctx, p.MemberID); err != nil {
		return nil, err
	}
	return appapi.ReadAllNotifications204Response{}, nil
}

// RegisterDevice stores this phone's push token.
func (h *Handlers) RegisterDevice(ctx context.Context, req appapi.RegisterDeviceRequestObject) (appapi.RegisterDeviceResponseObject, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.svc.RegisterDevice(ctx, p.MemberID, p.SessionID, req.Body.Token, string(req.Body.Platform)); err != nil {
		return nil, err
	}
	return appapi.RegisterDevice204Response{}, nil
}

// GetNotificationPreferences returns what the member has switched off.
func (h *Handlers) GetNotificationPreferences(ctx context.Context, _ appapi.GetNotificationPreferencesRequestObject) (appapi.GetNotificationPreferencesResponseObject, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	f, err := h.svc.Preferences(ctx, p.MemberID)
	return appapi.GetNotificationPreferences200JSONResponse{MonthlyNudge: f.Nudge, LeaderboardFinal: f.Board}, err
}

// UpdateNotificationPreferences switches pushes on or off.
func (h *Handlers) UpdateNotificationPreferences(ctx context.Context, req appapi.UpdateNotificationPreferencesRequestObject) (appapi.UpdateNotificationPreferencesResponseObject, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	f, err := h.svc.SetPreferences(ctx, p.MemberID, req.Body.MonthlyNudge, req.Body.LeaderboardFinal)
	return appapi.UpdateNotificationPreferences200JSONResponse{MonthlyNudge: f.Nudge, LeaderboardFinal: f.Board}, err
}
