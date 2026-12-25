package adminauth

import (
	"context"
	"errors"
	"fmt"

	"google.golang.org/api/idtoken"
)

// GoogleVerifier checks ID tokens from Google Identity Services with
// Google's own library: signature against Google's published keys,
// audience (our OAuth client ID) and expiry. It adds the issuer check.
type GoogleVerifier struct {
	ClientID string
}

var googleIssuers = map[string]bool{"accounts.google.com": true, "https://accounts.google.com": true}

// Verify validates the token and returns who it's for.
func (v GoogleVerifier) Verify(ctx context.Context, idToken string) (GoogleIdentity, error) {
	if v.ClientID == "" {
		return GoogleIdentity{}, errors.New("google: no client ID configured")
	}
	p, err := idtoken.Validate(ctx, idToken, v.ClientID)
	if err != nil {
		return GoogleIdentity{}, fmt.Errorf("google: %w", err)
	}
	if !googleIssuers[p.Issuer] {
		return GoogleIdentity{}, errors.New("google: wrong issuer")
	}
	email, _ := p.Claims["email"].(string)
	verified, _ := p.Claims["email_verified"].(bool)
	return GoogleIdentity{Sub: p.Subject, Email: email, EmailVerified: verified}, nil
}

// FakeVerifier accepts tokens from a map, for tests.
type FakeVerifier map[string]GoogleIdentity

// Verify looks the token up.
func (f FakeVerifier) Verify(_ context.Context, idToken string) (GoogleIdentity, error) {
	g, ok := f[idToken]
	if !ok {
		return GoogleIdentity{}, errors.New("unknown token")
	}
	return g, nil
}
