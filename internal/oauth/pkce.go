// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/oauth/pkce.go
// Purpose       : Random proof-of-possession material for one sign-in flow
// =============================================================================

// Package oauth runs the authorization-code + PKCE sign-in flows that the
// vendor CLIs use, so that this server can obtain its own credentials instead
// of depending on those CLIs being installed and logged in.
package oauth

import (
	// ===============================
	// standard library
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
)

// =============================================================================
//  PKCE - the secret half of a sign-in and the public value derived from it
// =============================================================================

// PKCE holds one exchange's proof-of-possession material. The verifier never
// leaves this process until the token exchange; only the challenge is put in
// the URL, which is the whole point of PKCE for a public client like this one.
type PKCE struct {
	// ================================================
	// the secret: known only to this process until the token exchange, and
	// what proves the exchange belongs to the flow that started it
	Verifier string

	// ================================================
	// the public half: safe in the authorization URL because the hash cannot
	// be run backwards to the verifier
	Challenge string

	// ================================================
	// named in the authorization request so the provider knows to hash the
	// verifier rather than compare it directly
	Method string
}

// =============================================================================
//  NewPKCE - generates a fresh verifier and its S256 challenge
// =============================================================================

// NewPKCE generates a fresh verifier and its S256 challenge.
func NewPKCE() (PKCE, error) {
	// ===============================
	// the verifier is the secret half and never leaves this process until the
	// token exchange, so it is generated per sign-in and never reused
	verifier, err := randomURLSafe(64)

	// ===============================
	// entropy failure is not recoverable here, so report it rather than
	// continuing with a weak verifier
	if err != nil {
		return PKCE{}, fmt.Errorf("generating PKCE verifier: %w", err)
	}

	// ===============================
	// S256 rather than plain: the URL, browser history and any proxy along
	// the way see only the hash
	sum := sha256.Sum256([]byte(verifier))
	return PKCE{
		Verifier:  verifier,
		Challenge: base64.RawURLEncoding.EncodeToString(sum[:]),
		Method:    "S256",
	}, nil
}

// =============================================================================
//  NewState - the value that ties a callback back to the request we made
// =============================================================================

// NewState returns the anti-CSRF value echoed back on the callback.
func NewState() (string, error) {
	// ===============================
	// shorter than the verifier because it only has to be unguessable for the
	// minutes a sign-in is open, not to withstand offline attack
	s, err := randomURLSafe(24)

	// ===============================
	// a predictable state would let a callback we did not start be accepted,
	// so there is no fallback worth taking
	if err != nil {
		return "", fmt.Errorf("generating state: %w", err)
	}
	return s, nil
}

// =============================================================================
//  randomURLSafe - n random bytes in a form that survives a query string
// =============================================================================

func randomURLSafe(n int) (string, error) {
	// ===============================
	// crypto/rand rather than math/rand: both values here are security
	// material, not identifiers
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}

	// ===============================
	// raw URL encoding leaves nothing that would need escaping in a redirect
	// or a form field, so the value travels unchanged
	return base64.RawURLEncoding.EncodeToString(b), nil
}
