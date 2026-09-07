// Package oauth runs the authorization-code + PKCE sign-in flows that the
// vendor CLIs use, so that this server can obtain its own credentials instead
// of depending on those CLIs being installed and logged in.
package oauth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
)

// PKCE holds one exchange's proof-of-possession material. The verifier never
// leaves this process until the token exchange; only the challenge is put in
// the URL, which is the whole point of PKCE for a public client like this one.
type PKCE struct {
	Verifier  string
	Challenge string
	Method    string
}

// NewPKCE generates a fresh verifier and its S256 challenge.
func NewPKCE() (PKCE, error) {
	verifier, err := randomURLSafe(64)
	if err != nil {
		return PKCE{}, fmt.Errorf("generating PKCE verifier: %w", err)
	}
	sum := sha256.Sum256([]byte(verifier))
	return PKCE{
		Verifier:  verifier,
		Challenge: base64.RawURLEncoding.EncodeToString(sum[:]),
		Method:    "S256",
	}, nil
}

// NewState returns the anti-CSRF value echoed back on the callback.
func NewState() (string, error) {
	s, err := randomURLSafe(24)
	if err != nil {
		return "", fmt.Errorf("generating state: %w", err)
	}
	return s, nil
}

func randomURLSafe(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
