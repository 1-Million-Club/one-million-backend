package identity

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"math/big"
)

// hasher keys every hash we store about a person (codes, IPs) with a server
// secret, so a database dump alone can't reverse them.
type hasher struct{ key []byte }

func (h hasher) sum(purpose, value string) []byte {
	m := hmac.New(sha256.New, h.key)
	m.Write([]byte(purpose))
	m.Write([]byte{0})
	m.Write([]byte(value))
	return m.Sum(nil)
}

// codeHash binds the code to the phone it was sent to.
func (h hasher) codeHash(phone, code string) []byte { return h.sum("otp", phone+":"+code) }

func (h hasher) ipHash(ip string) []byte { return h.sum("ip", ip) }

// newCode returns a uniformly random 6-digit code.
func newCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", fmt.Errorf("generating code: %w", err)
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

// newRefreshToken returns a random token and the SHA-256 we store. The token
// has 256 bits of entropy, so a plain hash is enough.
func newRefreshToken() (token string, hash []byte, err error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", nil, fmt.Errorf("generating refresh token: %w", err)
	}
	token = base64.RawURLEncoding.EncodeToString(b[:])
	return token, refreshHash(token), nil
}

func refreshHash(token string) []byte {
	s := sha256.Sum256([]byte(token))
	return s[:]
}
