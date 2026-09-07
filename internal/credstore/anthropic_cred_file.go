// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/credstore/anthropic_cred_file.go
// Purpose       : The JSON shape Claude Code keeps its OAuth credential in
// =============================================================================

package credstore

import (
	// ===============================
	// standard library
	"time"
)

// =============================================================================
//  anthropicCredFile - one document, whether it lands on disk or in a Keychain
// =============================================================================

// anthropicCredFile mirrors ~/.claude/.credentials.json.
type anthropicCredFile struct {
	// ================================================
	// the single key Claude Code writes; kept a pointer so an absent block is
	// distinguishable from an empty one
	OAuth *anthropicOAuth `json:"claudeAiOauth,omitempty"`
}

// =============================================================================
//  anthropicOAuth - the credential fields exactly as Claude Code names them
// =============================================================================

type anthropicOAuth struct {
	// ================================================
	// the two halves of the OAuth credential, under the vendor's own names
	AccessToken  string `json:"accessToken"`
	RefreshToken string `json:"refreshToken"`

	// ================================================
	// milliseconds, not seconds: this is a file written by a Node CLI
	ExpiresAt int64 `json:"expiresAt"` // unix milliseconds

	// ================================================
	// what the session was granted, and which subscription paid for it
	Scopes           []string `json:"scopes,omitempty"`
	SubscriptionType string   `json:"subscriptionType,omitempty"`
}

// =============================================================================
//  anthropicOAuth.toToken - the vendor's document as our normalised credential
// =============================================================================

func (a anthropicOAuth) toToken() Token {
	// ===============================
	// straight field mapping; the vendor's subscriptionType is our Plan
	t := Token{
		AccessToken:  a.AccessToken,
		RefreshToken: a.RefreshToken,
		Scopes:       a.Scopes,
		Plan:         a.SubscriptionType,
	}

	// ===============================
	// a missing or zero expiry stays the zero time, which Token reads as
	// "the provider did not say" rather than "expired in 1970"
	if a.ExpiresAt > 0 {
		t.Expires = time.UnixMilli(a.ExpiresAt)
	}
	return t
}

// =============================================================================
//  fromToken - our credential back in the vendor's shape, ready to be written
// =============================================================================

func fromToken(t Token) anthropicCredFile {
	// ===============================
	// writing every field back under the vendor's names, so Claude Code keeps
	// working from the same file after we refresh
	o := &anthropicOAuth{
		AccessToken:      t.AccessToken,
		RefreshToken:     t.RefreshToken,
		Scopes:           t.Scopes,
		SubscriptionType: t.Plan,
	}

	// ===============================
	// only write an expiry we actually have; a zero time would land as a
	// negative-lifetime credential the CLI would refresh immediately
	if !t.Expires.IsZero() {
		o.ExpiresAt = t.Expires.UnixMilli()
	}
	return anthropicCredFile{OAuth: o}
}
