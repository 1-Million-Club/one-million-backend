// Package server builds the HTTP handler: shared middleware, health checks,
// and the app and admin APIs generated from api/*.yaml.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/go-chi/chi/v5"
	validator "github.com/oapi-codegen/nethttp-middleware"

	"github.com/1-Million-Club/one-million-backend/internal/api/adminapi"
	"github.com/1-Million-Club/one-million-backend/internal/api/appapi"
	"github.com/1-Million-Club/one-million-backend/internal/platform/httpx"
)

const (
	appPrefix    = "/api/v1"
	adminPrefix  = "/admin/v1"
	maxBodyBytes = 256 << 10 // 256 KB: OCR text is the largest field
)

// Pinger is what readiness needs from the database.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Deps are the pieces the router is built from.
type Deps struct {
	Logger    *slog.Logger
	DB        Pinger
	App       appapi.StrictServerInterface
	Admin     adminapi.StrictServerInterface
	Auth      Authenticator      // checks member and claim tokens
	AdminAuth AdminAuthenticator // checks reviewer session cookies
	// SecureCookies marks the admin cookie Secure; identity.NewHandlers has
	// its own for the member cookie. Off only for local http.
	SecureCookies bool
	// TrustProxy takes the client IP from X-Real-Ip, which Traefik sets.
	// Leave it off unless a proxy we run is in front.
	TrustProxy bool
}

// New returns the full HTTP handler.
func New(d Deps) (http.Handler, error) {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	if d.App == nil {
		d.App = appapi.StrictUnimplemented{}
	}
	if d.Admin == nil {
		d.Admin = adminapi.StrictUnimplemented{}
	}

	r := chi.NewRouter()
	r.Use(httpx.RequestIDMiddleware(d.Logger), httpx.AccessLog, httpx.Recover, httpx.ClientIPMiddleware(d.TrustProxy))
	r.NotFound(func(w http.ResponseWriter, r *http.Request) { httpx.WriteError(w, r, httpx.ErrNotFound) })
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteError(w, r, httpx.ErrMethodNotAllowed)
	})

	r.Get("/livez", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	r.Get("/readyz", readiness(d.DB))

	appSpec, err := appapi.GetSpec()
	if err != nil {
		return nil, fmt.Errorf("loading app spec: %w", err)
	}
	adminSpec, err := adminapi.GetSpec()
	if err != nil {
		return nil, fmt.Errorf("loading admin spec: %w", err)
	}

	r.Route(appPrefix, func(sr chi.Router) {
		sr.Use(httpx.NoStore, httpx.LimitBody(maxBodyBytes), validate(appSpec, appPrefix))
		appapi.HandlerWithOptions(
			appapi.NewStrictHandlerWithOptions(d.App, []appapi.StrictMiddlewareFunc{
				requireToken(d.Auth, tokenKinds(appSpec)),
			}, appapi.StrictHTTPServerOptions{
				RequestErrorHandlerFunc:  requestError,
				ResponseErrorHandlerFunc: httpx.WriteError,
			}),
			appapi.ChiServerOptions{BaseRouter: sr, ErrorHandlerFunc: requestError},
		)
	})

	r.Route(adminPrefix, func(sr chi.Router) {
		sr.Use(httpx.NoStore, httpx.LimitBody(maxBodyBytes), validate(adminSpec, adminPrefix))
		adminapi.HandlerWithOptions(
			adminapi.NewStrictHandlerWithOptions(d.Admin, []adminapi.StrictMiddlewareFunc{
				requireAdmin(d.AdminAuth, tokenKinds(adminSpec), d.SecureCookies),
			}, adminapi.StrictHTTPServerOptions{
				RequestErrorHandlerFunc:  requestError,
				ResponseErrorHandlerFunc: httpx.WriteError,
			}),
			adminapi.ChiServerOptions{BaseRouter: sr, ErrorHandlerFunc: requestError},
		)
	})

	return r, nil
}

// readiness reports whether the database answers within 2 seconds.
func readiness(db Pinger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if db == nil {
			httpx.WriteError(w, r, httpx.NewError(http.StatusServiceUnavailable, "not_ready", "No database configured"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := db.Ping(ctx); err != nil {
			httpx.Logger(r.Context()).Warn("readiness check failed", "error", err)
			httpx.WriteError(w, r, httpx.NewError(http.StatusServiceUnavailable, "not_ready", "Database unavailable"))
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

// validate checks every request against the spec before a handler sees it:
// types, required fields, patterns, enums and limits. Tokens are checked by
// requireToken (app) and the admin cookie check (area 3), so the spec's
// security is skipped here.
func validate(spec *openapi3.T, prefix string) func(http.Handler) http.Handler {
	spec.Servers = nil // match paths only; hosts differ per environment
	return validator.OapiRequestValidatorWithOptions(spec, &validator.Options{
		Prefix:                prefix,
		DoNotValidateServers:  true,
		SilenceServersWarning: true,
		Options: openapi3filter.Options{
			AuthenticationFunc: openapi3filter.NoopAuthenticationFunc,
			MultiError:         true,
		},
		ErrorHandlerWithOpts: func(_ context.Context, err error, w http.ResponseWriter, r *http.Request, opts validator.ErrorHandlerOpts) {
			switch {
			case opts.MatchedRoute == nil && opts.StatusCode == http.StatusNotFound:
				httpx.WriteError(w, r, httpx.ErrNotFound)
			case opts.StatusCode == http.StatusMethodNotAllowed:
				httpx.WriteError(w, r, httpx.ErrMethodNotAllowed)
			default:
				httpx.WriteError(w, r, validationError(err))
			}
		},
	})
}

// validationError turns validator output into field-level details. The
// validator's own text can echo submitted values (a phone number, a code), so
// it is never sent or logged.
func validationError(err error) *httpx.Error {
	var maxBytes *http.MaxBytesError
	if errors.As(err, &maxBytes) {
		return httpx.ErrBodyTooLarge
	}
	var details []httpx.FieldError
	seen := map[string]bool{}
	add := func(field, code string) {
		if field == "" {
			field = "body"
		}
		if !seen[field] {
			seen[field] = true
			details = append(details, httpx.FieldError{Field: field, Code: code})
		}
	}

	var walk func(error)
	walk = func(e error) {
		var multi openapi3.MultiError
		if errors.As(e, &multi) {
			for _, m := range multi {
				walk(m)
			}
			return
		}
		var reqErr *openapi3filter.RequestError
		if errors.As(e, &reqErr) {
			if reqErr.Parameter != nil {
				add(reqErr.Parameter.Name, "invalid")
				return
			}
			var schemaErr *openapi3.SchemaError
			if errors.As(reqErr.Err, &schemaErr) {
				add(strings.Join(schemaErr.JSONPointer(), "."), schemaCode(schemaErr))
				return
			}
			var inner openapi3.MultiError
			if errors.As(reqErr.Err, &inner) {
				walk(inner)
				return
			}
			add("body", "invalid")
			return
		}
		var schemaErr *openapi3.SchemaError
		if errors.As(e, &schemaErr) {
			add(strings.Join(schemaErr.JSONPointer(), "."), schemaCode(schemaErr))
			return
		}
		add("body", "invalid")
	}
	walk(err)
	return httpx.Validation("The request has invalid fields", details...)
}

// schemaCode names the rule a field broke, without its value.
func schemaCode(e *openapi3.SchemaError) string {
	switch e.SchemaField {
	case "required":
		return "required"
	case "pattern", "format":
		return "bad_format"
	case "enum":
		return "not_allowed"
	case "minimum", "maximum", "minLength", "maxLength", "minItems", "maxItems", "minProperties":
		return "out_of_range"
	case "type":
		return "wrong_type"
	case "additionalProperties":
		return "unknown_field"
	default:
		return "invalid"
	}
}

// requestError handles bodies or parameters the generated code couldn't
// decode. Its message can quote the input, so a fixed text is sent instead.
func requestError(w http.ResponseWriter, r *http.Request, err error) {
	var maxBytes *http.MaxBytesError
	if errors.As(err, &maxBytes) {
		httpx.WriteError(w, r, httpx.ErrBodyTooLarge)
		return
	}
	httpx.WriteError(w, r, httpx.Validation("The request could not be read"))
}
