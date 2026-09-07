// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/credstore/anthropic_file.go
// Purpose       : The credential `claude login` leaves on disk, as a Source
// =============================================================================

package credstore

import (
	// ===============================
	// standard library
	"encoding/json"
	"errors"
	"os"
)

// =============================================================================
//  AnthropicFile - Claude Code's credential where it is kept as a plain file
// =============================================================================

// AnthropicFile is the credential written by `claude login` on platforms that
// keep it on disk (Linux, and macOS when the Keychain is unavailable).
type AnthropicFile struct {
	// ================================================
	// an explicit override for tests and for unusual installs; empty means
	// work it out from the environment
	Path string
}

// =============================================================================
//  AnthropicFile.Describe - names the file, so a failure says where to look
// =============================================================================

func (a AnthropicFile) Describe() string { return a.path() }

// =============================================================================
//  AnthropicFile.Load - reads whatever `claude login` last wrote
// =============================================================================

func (a AnthropicFile) Load() (Token, error) {
	// ===============================
	// reading the vendor's own file, never a copy of it
	buf, err := os.ReadFile(a.path())

	// ================================================
	// a missing file means the user simply never logged in with Claude Code,
	// which the Chain must be able to skip past; anything else is a real fault
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Token{}, ErrNotFound
		}
		return Token{}, err
	}

	// ===============================
	// decoding into the vendor's shape rather than ours
	var f anthropicCredFile
	if err := json.Unmarshal(buf, &f); err != nil {
		return Token{}, err
	}

	// ================================================
	// the file survives a logout with the block emptied, so a present file is
	// not by itself a credential
	if f.OAuth == nil || f.OAuth.AccessToken == "" {
		return Token{}, ErrNotFound
	}
	return f.OAuth.toToken(), nil
}

// =============================================================================
//  AnthropicFile.Save - writes a refreshed credential back for the CLI to use
// =============================================================================

func (a AnthropicFile) Save(t Token) error {
	// ===============================
	// atomic, because Claude Code may be reading this file at the same moment
	return writeJSONAtomic(a.path(), fromToken(t))
}

// =============================================================================
//  AnthropicFile.path - where Claude Code keeps the file on this machine
// =============================================================================

func (a AnthropicFile) path() string {
	// ===============================
	// an explicit setting always wins, so a test or an odd install can point
	// somewhere else
	if a.Path != "" {
		return Home(a.Path)
	}

	// ===============================
	// the CLI relocates its whole config directory on this variable, so we
	// have to follow it or we read a file nobody writes
	if h := os.Getenv("CLAUDE_CONFIG_DIR"); h != "" {
		return Home(h) + "/.credentials.json"
	}

	// ===============================
	// the vendor's default location
	return Home("~/.claude/.credentials.json")
}
