package server

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/1-Million-Club/one-million-backend/internal/adminauth"
	"github.com/1-Million-Club/one-million-backend/internal/api/adminapi"
	"github.com/1-Million-Club/one-million-backend/internal/api/appapi"
	"github.com/1-Million-Club/one-million-backend/internal/contributions"
	"github.com/1-Million-Club/one-million-backend/internal/identity"
	"github.com/1-Million-Club/one-million-backend/internal/leaderboard"
	"github.com/1-Million-Club/one-million-backend/internal/learn"
	"github.com/1-Million-Club/one-million-backend/internal/members"
	"github.com/1-Million-Club/one-million-backend/internal/notify"
	"github.com/1-Million-Club/one-million-backend/internal/platform/httpx"
)

// AdminHandlers joins the built admin handlers, the same way as AppHandlers.
type AdminHandlers struct {
	*adminauth.Handlers
	*ReviewHandlers
	unbuiltAdmin
}

// ReviewHandlers serve the review queue and decisions.
type ReviewHandlers = contributions.ReviewHandlers

type unbuiltAdmin struct{ adminapi.StrictUnimplemented }

var _ adminapi.StrictServerInterface = AdminHandlers{}

// AdminAuthenticator checks a reviewer's session cookie.
type AdminAuthenticator interface {
	Authenticate(ctx context.Context, token string, c adminauth.Client) (adminauth.Admin, error)
}

const kindAdmin = "admin"

// requireAdmin checks the session cookie on every admin operation the spec
// doesn't mark public. A request carrying a bearer token instead (a member's
// app token) gets 403. A dead cookie is cleared, and so is the cookie on sign-out.
func requireAdmin(auth AdminAuthenticator, kinds map[string]access, secure bool) adminapi.StrictMiddlewareFunc {
	return func(next adminapi.StrictHandlerFunc, operationID string) adminapi.StrictHandlerFunc {
		want, known := kinds[strings.ToLower(operationID)]
		signOut := strings.EqualFold(operationID, "signOut")
		return func(ctx context.Context, w http.ResponseWriter, r *http.Request, req any) (any, error) {
			client := adminauth.Client{IP: httpx.ClientIP(ctx), UserAgent: r.UserAgent()}
			ctx = adminauth.WithClient(ctx, client)
			if !known {
				return nil, adminauth.ErrUnauthorized
			}
			if want.public {
				return next(ctx, w, r, req)
			}
			if !slices.Contains(want.kinds, kindAdmin) {
				return nil, adminauth.ErrUnauthorized
			}
			cookie, err := r.Cookie(adminauth.CookieName)
			if err != nil || cookie.Value == "" {
				if _, ok := bearer(r); ok {
					return nil, adminauth.ErrForbidden
				}
				return nil, adminauth.ErrUnauthorized
			}
			if auth == nil {
				return nil, adminauth.ErrUnauthorized
			}
			a, err := auth.Authenticate(ctx, cookie.Value, client)
			if err != nil {
				http.SetCookie(w, adminauth.ClearCookie(secure))
				return nil, err
			}
			resp, err := next(adminauth.WithAdmin(ctx, a), w, r, req)
			if signOut && err == nil {
				http.SetCookie(w, adminauth.ClearCookie(secure))
			}
			return resp, err
		}
	}
}

// AppHandlers joins the built app handlers. Each module's handlers are
// embedded at the top level; anything not built yet falls through to the
// deeper StrictUnimplemented and answers 501.
type AppHandlers struct {
	*IdentityHandlers
	*MembersHandlers
	*ContributionsHandlers
	*LeaderboardHandlers
	*NotifyHandlers
	*LearnHandlers
	unbuiltApp
}

// Each module calls its type Handlers, so each gets a name here to be
// embedded in AppHandlers.
type (
	// IdentityHandlers serve sign-in and the claim step.
	IdentityHandlers = identity.Handlers
	// MembersHandlers serve the member's own settings.
	MembersHandlers = members.Handlers
	// ContributionsHandlers serve contributions, proof files and institutions.
	ContributionsHandlers = contributions.Handlers
	// LeaderboardHandlers serve the monthly board.
	LeaderboardHandlers = leaderboard.Handlers
	// NotifyHandlers serve the inbox and push settings.
	NotifyHandlers = notify.Handlers
	// LearnHandlers serve the Learn catalogue.
	LearnHandlers = learn.Handlers
)

type unbuiltApp struct{ appapi.StrictUnimplemented }

var _ appapi.StrictServerInterface = AppHandlers{}

// Authenticator checks a bearer token for a token kind.
type Authenticator interface {
	Authenticate(raw, wantKind string) (identity.Principal, error)
}

// Security scheme names in api/app.yaml, and the token kind each accepts.
var schemeKinds = map[string]string{
	"memberToken":  identity.KindMember,
	"claimToken":   identity.KindClaim,
	"adminSession": kindAdmin,
}

// access is what an operation needs: nothing (public), or one of the kinds.
type access struct {
	public bool
	kinds  []string
}

// tokenKinds reads each operation's security from the spec, keyed by the
// lower-cased operationId (the generated code passes "RequestOtp" for
// "requestOtp"). `security: []`
// makes an operation public. A scheme we don't know adds no kind, so an
// operation that lists only unknown schemes accepts no token at all.
func tokenKinds(spec *openapi3.T) map[string]access {
	out := map[string]access{}
	for _, item := range spec.Paths.Map() {
		for _, op := range item.Operations() {
			reqs := spec.Security
			if op.Security != nil {
				reqs = *op.Security
			}
			a := access{public: len(reqs) == 0}
			for _, req := range reqs {
				if len(req) == 0 {
					a.public = true
				}
				for name := range req {
					if k, ok := schemeKinds[name]; ok {
						a.kinds = append(a.kinds, k)
					}
				}
			}
			out[strings.ToLower(op.OperationID)] = a
		}
	}
	return out
}

// requireToken returns strict middleware that checks the bearer token an
// operation's security asks for and puts the Principal in the context.
// An operation the spec doesn't know is refused, so nothing is open by accident.
func requireToken(auth Authenticator, kinds map[string]access) appapi.StrictMiddlewareFunc {
	return func(next appapi.StrictHandlerFunc, operationID string) appapi.StrictHandlerFunc {
		want, known := kinds[strings.ToLower(operationID)]
		return func(ctx context.Context, w http.ResponseWriter, r *http.Request, req any) (any, error) {
			if !known {
				return nil, identity.ErrUnauthorized
			}
			if want.public {
				return next(ctx, w, r, req)
			}
			raw, ok := bearer(r)
			if !ok || auth == nil {
				return nil, identity.ErrUnauthorized
			}
			for _, kind := range want.kinds {
				if p, err := auth.Authenticate(raw, kind); err == nil {
					return next(identity.WithPrincipal(ctx, p), w, r, req)
				}
			}
			return nil, identity.ErrUnauthorized
		}
	}
}

func bearer(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if len(h) <= len(prefix) || !strings.EqualFold(h[:len(prefix)], prefix) {
		return "", false
	}
	return strings.TrimSpace(h[len(prefix):]), true
}
