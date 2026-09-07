// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/credstore/anthropic_keychain.go
// Purpose       : Claude Code's macOS Keychain credential, as a Source
// =============================================================================

package credstore

import (
	// ===============================
	// standard library
	"encoding/json"
)

// =============================================================================
//  AnthropicKeychain - the macOS half of where Claude Code hides its session
// =============================================================================

// AnthropicKeychain reads the credential Claude Code stores in the macOS
// login Keychain. On other platforms Load always reports ErrNotFound.
type AnthropicKeychain struct {
	// ================================================
	// overridable only so a test or a future CLI rename does not need a code
	// change

	// Service defaults to "Claude Code-credentials".
	Service string
}

// =============================================================================
//  AnthropicKeychain.Describe - names the Keychain item for diagnostics
// =============================================================================

func (k AnthropicKeychain) Describe() string { return "macOS Keychain: " + k.service() }

// =============================================================================
//  AnthropicKeychain.Load - reads the Keychain item Claude Code wrote
// =============================================================================

func (k AnthropicKeychain) Load() (Token, error) {
	// ===============================
	// away from macOS this reports ErrNotFound, which is what lets the Chain
	// fall through to the file-backed source
	raw, err := keychainGet(k.service())
	if err != nil {
		return Token{}, err
	}

	// ===============================
	// the Keychain item holds the same JSON document as the disk file
	var f anthropicCredFile
	if err := json.Unmarshal([]byte(raw), &f); err != nil {
		return Token{}, err
	}

	// ================================================
	// the item outlives a logout with its credential blanked, so its presence
	// is not by itself proof of a session
	if f.OAuth == nil || f.OAuth.AccessToken == "" {
		return Token{}, ErrNotFound
	}
	return f.OAuth.toToken(), nil
}

// =============================================================================
//  AnthropicKeychain.Save - puts a refreshed credential back in the Keychain
// =============================================================================

func (k AnthropicKeychain) Save(t Token) error {
	// ===============================
	// compact rather than indented: nothing reads a Keychain item by eye
	buf, err := json.Marshal(fromToken(t))
	if err != nil {
		return err
	}

	// ===============================
	// writing it back is what keeps Claude Code on the session we just renewed
	return keychainSet(k.service(), string(buf))
}

// =============================================================================
//  AnthropicKeychain.service - the Keychain item name to read and write
// =============================================================================

func (k AnthropicKeychain) service() string {
	// ===============================
	// an explicit name wins; otherwise use the one the vendor registers
	if k.Service != "" {
		return k.Service
	}
	return "Claude Code-credentials"
}
