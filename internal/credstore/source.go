// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/credstore/source.go
// Purpose       : The contract a place that holds a credential must satisfy
// =============================================================================

package credstore

import (
	// ===============================
	// standard library
	"errors"
)

// =============================================================================
//  ErrNotFound - the one sentinel every source raises for "nothing stored"
// =============================================================================

// ErrNotFound means no credential of this kind exists on this machine — the
// user has not logged in with the corresponding CLI.
var ErrNotFound = errors.New("credential not found")

// =============================================================================
//  Source - the read/write contract shared by every credential location
// =============================================================================

// Source is a place credentials live: a JSON file, the macOS Keychain, an
// environment variable.
type Source interface {
	// ================================================
	// naming the source is what turns "refresh failed" into an error the user
	// can act on, because it points at the file to go and look at

	// Describe names the source for diagnostics, e.g. "~/.codex/auth.json".
	Describe() string

	// ================================================
	// absence is a normal state, not a fault, so it has its own sentinel and
	// callers can fall through to the next source

	// Load reads the current credential. It returns ErrNotFound if absent.
	Load() (Token, error)

	// ================================================
	// writing back is what keeps this server and the vendor CLI on the same
	// session; a source that physically cannot write is still a valid source

	// Save persists a refreshed credential. Sources that cannot write (env
	// vars) should return nil and simply not persist.
	Save(Token) error
}
