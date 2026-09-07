// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/credstore/token.go
// Purpose       : The normalised credential every OAuth provider is reduced to
// =============================================================================

package credstore

import (
	// ===============================
	// standard library
	"time"
)

// =============================================================================
//  Token - one credential in the single shape the rest of the server works in
// =============================================================================

// Token is the normalised credential shared by every OAuth-based provider.
type Token struct {
	// ================================================
	// the bearer half, and the only field that goes upstream on a request
	AccessToken string

	// ================================================
	// spent to obtain a new access token once the old one lapses; losing it
	// means the user has to run the vendor CLI login again
	RefreshToken string

	// ================================================
	// the issuer's signed statement about who this is, kept because the
	// account id and plan below are read out of it
	IDToken string

	// ================================================
	// the backend bills an account rather than a token, and expects it echoed
	// back in a header
	AccountID string

	// ================================================
	// zero means the provider never stated a lifetime, which is not the same
	// as expired
	Expires time.Time

	// ================================================
	// what the credential was granted for, so a re-login can ask for the same
	// set again
	Scopes []string

	// ================================================
	// the subscription tier, which decides what the provider will serve
	Plan string
}

// =============================================================================
//  Token.Expired - whether this credential must be refreshed before it is used
// =============================================================================

// Expired reports whether the token is at or past its expiry, with a skew
// margin so we refresh slightly early rather than racing a 401.
func (t Token) Expired(skew time.Duration) bool {
	// ===============================
	// nothing usable to send, so treat it as expired and push the caller down
	// the refresh path instead of issuing an unauthenticated request
	if t.AccessToken == "" {
		return true
	}

	// ===============================
	// an opaque token with no stated lifetime: guessing an expiry would throw
	// away credentials that still work, so let upstream be the judge
	if t.Expires.IsZero() {
		return false // provider does not tell us; rely on 401 handling
	}

	// ===============================
	// the skew pays for the refresh round trip, so a token never dies while a
	// request is already in flight
	return time.Now().Add(skew).After(t.Expires)
}
