// Package httpx holds the HTTP pieces every handler shares: the one error
// body, JSON writing, request IDs, logging and panic recovery.
package httpx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

// Error is an error with an HTTP status and a stable code. Handlers return it;
// WriteError turns it into the ApiError body from api/*.yaml.
type Error struct {
	Status  int
	Code    string
	Message string
	Details []FieldError
	// RetryAfter, when set, is sent as the Retry-After header (whole seconds).
	RetryAfter time.Duration
}

// FieldError points at one invalid field.
type FieldError struct {
	Field string `json:"field"`
	Code  string `json:"code"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// NewError builds an Error.
func NewError(status int, code, message string) *Error {
	return &Error{Status: status, Code: code, Message: message}
}

// Errors used across the API. Codes are part of the contract: never rename one.
var (
	ErrNotImplemented   = NewError(http.StatusNotImplemented, "not_implemented", "This endpoint isn't built yet")
	ErrNotFound         = NewError(http.StatusNotFound, "not_found", "Not found")
	ErrMethodNotAllowed = NewError(http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed")
	ErrInternal         = NewError(http.StatusInternalServerError, "internal", "Something went wrong")
	ErrBodyTooLarge     = NewError(http.StatusRequestEntityTooLarge, "body_too_large", "Request body is too large")
)

// Validation returns a 400 validation_failed error.
func Validation(message string, details ...FieldError) *Error {
	return &Error{Status: http.StatusBadRequest, Code: "validation_failed", Message: message, Details: details}
}

type apiError struct {
	Code    string       `json:"code"`
	Message string       `json:"message"`
	TraceID string       `json:"traceId"`
	Details []FieldError `json:"details,omitempty"`
}

// WriteError writes err as an ApiError body. Anything that isn't an *Error
// becomes a 500, and its text is logged, never sent.
func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	var e *Error
	if !errors.As(err, &e) {
		var maxBytes *http.MaxBytesError
		if errors.As(err, &maxBytes) {
			e = ErrBodyTooLarge
		} else {
			Logger(r.Context()).Error("request failed", "error", err)
			e = ErrInternal
		}
	}
	if e.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(e.RetryAfter.Seconds()))))
	}
	WriteJSON(w, e.Status, apiError{
		Code:    e.Code,
		Message: e.Message,
		TraceID: RequestID(r.Context()),
		Details: e.Details,
	})
}

// WriteJSON writes v as JSON with the given status.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v) // the client may have gone; nothing left to tell it
}

type ctxKey int

const (
	requestIDKey ctxKey = iota
	loggerKey
	clientIPKey
)

// ClientIP returns the caller's IP address, as ClientIPMiddleware found it.
func ClientIP(ctx context.Context) string {
	ip, _ := ctx.Value(clientIPKey).(string)
	return ip
}

// ClientIPMiddleware records the caller's IP for rate limits. With trustProxy
// it reads X-Real-Ip, which Traefik overwrites on every request; otherwise it
// uses the TCP peer. The IP is never logged.
func ClientIPMiddleware(trustProxy bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := ""
			if trustProxy {
				ip = strings.TrimSpace(r.Header.Get("X-Real-Ip"))
			}
			if ip == "" {
				ip = r.RemoteAddr
				if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
					ip = host
				}
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), clientIPKey, ip)))
		})
	}
}

// RequestID returns the ID given to this request, or "" outside a request.
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey).(string)
	return id
}

// Logger returns the request's logger (tagged with its trace ID), or the default.
func Logger(ctx context.Context) *slog.Logger {
	if l, ok := ctx.Value(loggerKey).(*slog.Logger); ok {
		return l
	}
	return slog.Default()
}

// RequestIDMiddleware gives every request a random ID, returned in
// X-Request-Id and as traceId in errors. A client-sent ID is ignored, so log
// lines can't be forged or joined across users.
func RequestIDMiddleware(base *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var b [8]byte
			_, _ = rand.Read(b[:])
			id := hex.EncodeToString(b[:])
			w.Header().Set("X-Request-Id", id)
			ctx := context.WithValue(r.Context(), requestIDKey, id)
			ctx = context.WithValue(ctx, loggerKey, base.With("traceId", id))
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

// WriteHeader records the status before passing it on.
func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// AccessLog logs one line per request: method, route pattern, status and
// duration. It never logs bodies, query strings or IPs, since those can carry
// phone numbers, codes and amounts.
func AccessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)

		route := r.URL.Path
		if rc := chi.RouteContext(r.Context()); rc != nil && rc.RoutePattern() != "" {
			route = rc.RoutePattern()
		}
		level := slog.LevelInfo
		if rec.status >= 500 && rec.status != http.StatusNotImplemented {
			level = slog.LevelError
		}
		Logger(r.Context()).Log(r.Context(), level, "request",
			"method", r.Method,
			"route", route,
			"status", rec.status,
			"durationMs", time.Since(start).Milliseconds(),
		)
	})
}

// Recover turns a panic into a 500 ApiError and logs the stack.
func Recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if err, ok := v.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(v)
				}
				Logger(r.Context()).Error("panic", "value", v, "stack", string(debug.Stack()))
				WriteError(w, r, ErrInternal)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// NoStore marks responses as never cacheable. Every API response is personal.
func NoStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// LimitBody caps request bodies. Files go straight to R2, so JSON bodies stay small.
func LimitBody(maxBytes int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
			next.ServeHTTP(w, r)
		})
	}
}
