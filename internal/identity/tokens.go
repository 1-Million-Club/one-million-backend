package identity

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// Token kinds. A claim token only reaches the claim routes.
const (
	KindMember = "member"
	KindClaim  = "claim"
)

const (
	tokenIssuer   = "onemc"
	tokenAudience = "onemc-app"
)

// Principal is who a request is acting as.
type Principal struct {
	MemberID  string
	SessionID int64
	Kind      string
}

type claims struct {
	Kind string `json:"knd"`
	jwt.RegisteredClaims
}

type signer struct{ key []byte }

func (s signer) sign(p Principal, issuedAt, expiresAt time.Time) (string, error) {
	c := claims{
		Kind: p.Kind,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    tokenIssuer,
			Audience:  jwt.ClaimStrings{tokenAudience},
			Subject:   p.MemberID,
			ID:        strconv.FormatInt(p.SessionID, 10),
			IssuedAt:  jwt.NewNumericDate(issuedAt),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
		},
	}
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, c).SignedString(s.key)
	if err != nil {
		return "", fmt.Errorf("signing token: %w", err)
	}
	return tok, nil
}

var errBadToken = errors.New("invalid token")

// parse checks signature, algorithm, issuer, audience and expiry.
func (s signer) parse(raw string, now time.Time) (Principal, error) {
	var c claims
	_, err := jwt.ParseWithClaims(raw, &c, func(*jwt.Token) (any, error) { return s.key, nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(tokenIssuer),
		jwt.WithAudience(tokenAudience),
		jwt.WithExpirationRequired(),
		jwt.WithTimeFunc(func() time.Time { return now }),
	)
	if err != nil {
		return Principal{}, errBadToken
	}
	sid, err := strconv.ParseInt(c.ID, 10, 64)
	if err != nil || c.Subject == "" || (c.Kind != KindMember && c.Kind != KindClaim) {
		return Principal{}, errBadToken
	}
	return Principal{MemberID: c.Subject, SessionID: sid, Kind: c.Kind}, nil
}
