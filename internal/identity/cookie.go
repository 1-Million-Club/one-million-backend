package identity

import (
	"net/http"
	"time"

	"github.com/1-Million-Club/one-million-backend/internal/api/appapi"
)

// RefreshCookie is the browser's refresh token, as named in api/app.yaml.
const RefreshCookie = "onemc_refresh"

// refreshCookie holds the refresh token for browsers. HttpOnly keeps it from
// scripts, SameSite=Strict keeps other sites from sending it, and the path
// limits it to the auth calls. A negative maxAge deletes it.
func (h *Handlers) refreshCookie(token string, maxAge int) *string {
	s := (&http.Cookie{ //nolint:gosec // Secure is off only for local http; HttpOnly and SameSite are always set
		Name: RefreshCookie, Value: token, Path: "/api/v1/auth",
		MaxAge: maxAge, HttpOnly: true, Secure: h.secure, SameSite: http.SameSiteStrictMode,
	}).String()
	return &s
}

// session is the API's view of a session. For browsers the refresh token
// goes in the returned cookie and is left out of the body.
func (h *Handlers) session(t *Tokens, browser bool) (body appapi.Session, setCookie *string) {
	body = appapi.Session{AccessToken: t.AccessToken, AccessExpiresAt: t.AccessExpiresAt, SessionExpiresAt: t.SessionExpiresAt}
	if !browser {
		body.RefreshToken = &t.RefreshToken
		return body, nil
	}
	left := int(t.SessionExpiresAt.Sub(h.svc.now()) / time.Second)
	return body, h.refreshCookie(t.RefreshToken, max(left, 1))
}
