package identity

import (
	"context"

	"github.com/1-Million-Club/one-million-backend/internal/api/appapi"
	"github.com/1-Million-Club/one-million-backend/internal/platform/httpx"
)

type principalKey struct{}

// WithPrincipal stores who the request acts as.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// PrincipalFrom returns who the request acts as, if anyone.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	return p, ok
}

func principal(ctx context.Context) (Principal, error) {
	p, ok := PrincipalFrom(ctx)
	if !ok {
		return Principal{}, ErrUnauthorized
	}
	return p, nil
}

// Handlers serve the sign-in and claim operations of api/app.yaml.
type Handlers struct {
	svc    *Service
	secure bool
}

// NewHandlers wraps a Service. secureCookies is false only for local http.
func NewHandlers(svc *Service, secureCookies bool) *Handlers {
	return &Handlers{svc: svc, secure: secureCookies}
}

// RequestOtp sends a code.
func (h *Handlers) RequestOtp(ctx context.Context, req appapi.RequestOtpRequestObject) (appapi.RequestOtpResponseObject, error) {
	sent, err := h.svc.RequestOTP(ctx, req.Body.Phone, httpx.ClientIP(ctx))
	if err != nil {
		return nil, err
	}
	return appapi.RequestOtp202JSONResponse{
		Channel:            appapi.OtpRequestResultChannel(sent.Channel),
		ExpiresInSeconds:   int(sent.ExpiresIn.Seconds()),
		ResendAfterSeconds: int(sent.ResendAfter.Seconds()),
	}, nil
}

// VerifyOtp checks a code and signs in, or starts a claim.
func (h *Handlers) VerifyOtp(ctx context.Context, req appapi.VerifyOtpRequestObject) (appapi.VerifyOtpResponseObject, error) {
	v, err := h.svc.VerifyOTP(ctx, req.Body.Phone, req.Body.Code, "")
	if err != nil {
		return nil, err
	}
	if v.Session != nil {
		s, cookie := h.session(v.Session, req.Params.XClient != nil)
		return appapi.VerifyOtp200JSONResponse{
			Body:    appapi.OtpVerificationResult{Outcome: "signed_in", Session: &s},
			Headers: appapi.VerifyOtp200ResponseHeaders{SetCookie: cookie},
		}, nil
	}
	secs := int(ClaimTTL.Seconds())
	return appapi.VerifyOtp200JSONResponse{Body: appapi.OtpVerificationResult{
		Outcome: "claim_required", ClaimToken: &v.ClaimToken, ClaimExpiresInSeconds: &secs,
	}}, nil
}

// RefreshTokens rotates the refresh token. A token that came in the cookie
// only ever goes back in the cookie, so a script can't ask for it as JSON.
func (h *Handlers) RefreshTokens(ctx context.Context, req appapi.RefreshTokensRequestObject) (appapi.RefreshTokensResponseObject, error) {
	var token string
	browser := req.Params.XClient != nil
	switch {
	case req.Body != nil:
		token = req.Body.RefreshToken
	case req.Params.OnemcRefresh != nil:
		token, browser = *req.Params.OnemcRefresh, true
	default:
		return nil, ErrUnauthorized
	}
	t, err := h.svc.Refresh(ctx, token)
	if err != nil {
		return nil, err
	}
	body, cookie := h.session(&t, browser)
	return appapi.RefreshTokens200JSONResponse{Body: body, Headers: appapi.RefreshTokens200ResponseHeaders{SetCookie: cookie}}, nil
}

// Logout ends the current session and clears the browser's cookie.
func (h *Handlers) Logout(ctx context.Context, _ appapi.LogoutRequestObject) (appapi.LogoutResponseObject, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.svc.Logout(ctx, p); err != nil {
		return nil, err
	}
	return appapi.Logout204Response{Headers: appapi.Logout204ResponseHeaders{SetCookie: h.refreshCookie("", -1)}}, nil
}

// GetClaim shows the membership to confirm.
func (h *Handlers) GetClaim(ctx context.Context, _ appapi.GetClaimRequestObject) (appapi.GetClaimResponseObject, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	info, err := h.svc.GetClaim(ctx, p)
	if err != nil {
		return nil, err
	}
	out := appapi.GetClaim200JSONResponse{Name: info.Name, CohortYear: info.CohortYear}
	if info.IntakeLabel != "" {
		out.IntakeLabel = &info.IntakeLabel
	}
	return out, nil
}

// ConfirmClaim claims the account and signs in.
func (h *Handlers) ConfirmClaim(ctx context.Context, req appapi.ConfirmClaimRequestObject) (appapi.ConfirmClaimResponseObject, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	t, err := h.svc.ConfirmClaim(ctx, p, "")
	if err != nil {
		return nil, err
	}
	body, cookie := h.session(&t, req.Params.XClient != nil)
	return appapi.ConfirmClaim200JSONResponse{Body: body, Headers: appapi.ConfirmClaim200ResponseHeaders{SetCookie: cookie}}, nil
}

// DisputeClaim stops the claim and flags the account.
func (h *Handlers) DisputeClaim(ctx context.Context, _ appapi.DisputeClaimRequestObject) (appapi.DisputeClaimResponseObject, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.svc.DisputeClaim(ctx, p); err != nil {
		return nil, err
	}
	return appapi.DisputeClaim204Response{}, nil
}
