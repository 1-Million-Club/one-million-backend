package adminauth

import (
	"context"
	"fmt"
	"net/http"

	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/1-Million-Club/one-million-backend/internal/api/adminapi"
)

// CookieName is the session cookie, as named in api/admin.yaml.
const CookieName = "onemc_admin"

// SessionCookie holds the session token. HttpOnly keeps it from scripts,
// SameSite=Strict keeps other sites from sending it, and the path limits it
// to the admin API. secure is off only for local http development.
func SessionCookie(token string, secure bool) *http.Cookie {
	return &http.Cookie{ //nolint:gosec // Secure is off only for local http; HttpOnly and SameSite are always set
		Name: CookieName, Value: token, Path: "/admin/v1",
		MaxAge: int(SessionTTL.Seconds()), HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode,
	}
}

// ClearCookie tells the browser to drop the session cookie.
func ClearCookie(secure bool) *http.Cookie {
	return &http.Cookie{ //nolint:gosec // as SessionCookie
		Name: CookieName, Value: "", Path: "/admin/v1",
		MaxAge: -1, HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode,
	}
}

type (
	adminKey  struct{}
	clientKey struct{}
)

// WithAdmin stores the signed-in reviewer.
func WithAdmin(ctx context.Context, a Admin) context.Context {
	return context.WithValue(ctx, adminKey{}, a)
}

// AdminFrom returns the signed-in reviewer, if any.
func AdminFrom(ctx context.Context) (Admin, bool) {
	a, ok := ctx.Value(adminKey{}).(Admin)
	return a, ok
}

// WithClient stores where the request came from.
func WithClient(ctx context.Context, c Client) context.Context {
	return context.WithValue(ctx, clientKey{}, c)
}

// ClientFrom returns where the request came from.
func ClientFrom(ctx context.Context) Client {
	c, _ := ctx.Value(clientKey{}).(Client)
	return c
}

// Handlers serve the auth operations of api/admin.yaml.
type Handlers struct {
	svc    *Service
	secure bool
}

// NewHandlers wraps a Service. secureCookies is false only for local http.
func NewHandlers(svc *Service, secureCookies bool) *Handlers {
	return &Handlers{svc: svc, secure: secureCookies}
}

func toAPI(a Admin) (adminapi.Admin, error) {
	id, err := uuid.Parse(a.ID)
	if err != nil {
		return adminapi.Admin{}, fmt.Errorf("admin id: %w", err)
	}
	return adminapi.Admin{
		Id: id, Email: openapi_types.Email(a.Email), Name: a.Name, Role: adminapi.AdminRole(a.Role),
	}, nil
}

// CreateGoogleSession signs a reviewer in and sets the cookie.
func (h *Handlers) CreateGoogleSession(ctx context.Context, req adminapi.CreateGoogleSessionRequestObject) (adminapi.CreateGoogleSessionResponseObject, error) {
	token, a, err := h.svc.SignIn(ctx, req.Body.IdToken, ClientFrom(ctx))
	if err != nil {
		return nil, err
	}
	body, err := toAPI(a)
	if err != nil {
		return nil, err
	}
	cookie := SessionCookie(token, h.secure).String()
	return adminapi.CreateGoogleSession200JSONResponse{
		Body:    body,
		Headers: adminapi.CreateGoogleSession200ResponseHeaders{SetCookie: &cookie},
	}, nil
}

// SignOut ends the session. The route guard clears the cookie.
func (h *Handlers) SignOut(ctx context.Context, _ adminapi.SignOutRequestObject) (adminapi.SignOutResponseObject, error) {
	a, ok := AdminFrom(ctx)
	if !ok {
		return nil, ErrUnauthorized
	}
	if err := h.svc.SignOut(ctx, a); err != nil {
		return nil, err
	}
	return adminapi.SignOut204Response{}, nil
}

// GetAdminMe returns the signed-in reviewer.
func (h *Handlers) GetAdminMe(ctx context.Context, _ adminapi.GetAdminMeRequestObject) (adminapi.GetAdminMeResponseObject, error) {
	a, ok := AdminFrom(ctx)
	if !ok {
		return nil, ErrUnauthorized
	}
	body, err := toAPI(a)
	if err != nil {
		return nil, err
	}
	return adminapi.GetAdminMe200JSONResponse(body), nil
}
