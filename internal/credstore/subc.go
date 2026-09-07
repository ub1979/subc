// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/credstore/subc.go
// Purpose       : This server's own credential file, one entry per provider
// =============================================================================

package credstore

import (
	// ===============================
	// standard library
	"encoding/json"
	"errors"
	"os"
	"sync"
	"time"
)

// =============================================================================
//  storeMu - one lock for a file every provider writes to
// =============================================================================

// storeMu serialises read-modify-write across every SubcFile instance, since
// all providers share one file.
var storeMu sync.Mutex

// =============================================================================
//  SubcFile - the credential this server wrote itself, preferred over the CLIs
// =============================================================================

// SubcFile is this server's own credential store: one file holding an entry
// per provider, written when the user signs in through subc itself.
//
// It is tried before the vendor CLI files, so that a login performed here wins
// over a stale session left behind by a CLI, while a user who has only ever
// used the CLI still works with no setup.
type SubcFile struct {
	// ================================================
	// an explicit override for tests and unusual installs

	// Path defaults to ~/.config/subc/credentials.json.
	Path string

	// ================================================
	// one file holds every provider, so the key is what selects a row rather
	// than the file name

	// Key is the provider name this source reads and writes, e.g. "codex".
	Key string
}

// =============================================================================
//  subcStoreFile - the whole document, all providers together
// =============================================================================

// subcStoreFile is the on-disk shape.
type subcStoreFile struct {
	// ================================================
	// stamped so a future format change can migrate rather than misread
	Version int `json:"version"`

	// ================================================
	// keyed by provider, which is what lets one provider be rewritten without
	// disturbing the others
	Credentials map[string]storedCred `json:"credentials"`
}

// =============================================================================
//  storedCred - one provider's row, in our own field names
// =============================================================================

type storedCred struct {
	// ================================================
	// the credential itself, with only the access token ever required
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token,omitempty"`
	IDToken      string `json:"id_token,omitempty"`

	// ================================================
	// who the credential belongs to, echoed back to the provider in headers
	AccountID string `json:"account_id,omitempty"`

	// ================================================
	// seconds rather than the milliseconds the vendor files use, because this
	// file is ours and Unix seconds are what Go hands back
	ExpiresAt int64 `json:"expires_at,omitempty"` // unix seconds

	// ================================================
	// what the session was granted, and which subscription paid for it
	Scopes []string `json:"scopes,omitempty"`
	Plan   string   `json:"plan,omitempty"`

	// ================================================
	// for the human reading the file when a login misbehaves
	UpdatedAt string `json:"updated_at,omitempty"`
}

// =============================================================================
//  SubcStorePath - where this server keeps its credentials on this machine
// =============================================================================

func SubcStorePath(override string) string {
	// ===============================
	// an explicit setting always wins, so a test can point somewhere else
	if override != "" {
		return Home(override)
	}

	// ===============================
	// the environment is how an operator relocates the file, for instance
	// onto an encrypted volume
	if p := os.Getenv("SUBC_CREDENTIALS"); p != "" {
		return Home(p)
	}

	// ================================================
	// with no home directory there is nowhere sensible to put it, so fall
	// back to the working directory rather than failing the sign-in outright
	home, err := os.UserHomeDir()
	if err != nil {
		return "subc-credentials.json"
	}

	// ===============================
	// the default location, under the usual per-user config directory
	return home + "/.config/subc/credentials.json"
}

// =============================================================================
//  SubcFile.Describe - names the file and the row, since one file holds many
// =============================================================================

func (s SubcFile) Describe() string { return s.path() + " (" + s.Key + ")" }

// =============================================================================
//  SubcFile.Load - reads this provider's row out of the shared file
// =============================================================================

func (s SubcFile) Load() (Token, error) {
	// ===============================
	// every provider shares the file, so even a read is serialised against a
	// concurrent rewrite
	storeMu.Lock()
	defer storeMu.Unlock()

	// ===============================
	// the whole document has to be read to reach one row
	f, err := readSubcStore(s.path())
	if err != nil {
		return Token{}, err
	}

	// ================================================
	// signed in to other providers but not this one is a normal state, and
	// the Chain falls through to the vendor CLI on it
	c, ok := f.Credentials[s.Key]
	if !ok || c.AccessToken == "" {
		return Token{}, ErrNotFound
	}

	// ===============================
	// our own field names map straight across
	tok := Token{
		AccessToken:  c.AccessToken,
		RefreshToken: c.RefreshToken,
		IDToken:      c.IDToken,
		AccountID:    c.AccountID,
		Scopes:       c.Scopes,
		Plan:         c.Plan,
	}

	// ===============================
	// an absent expiry stays the zero time, which Token reads as "the
	// provider did not say" rather than "expired in 1970"
	if c.ExpiresAt > 0 {
		tok.Expires = time.Unix(c.ExpiresAt, 0)
	}
	return tok, nil
}

// =============================================================================
//  SubcFile.Save - rewrites this provider's row, leaving the others untouched
// =============================================================================

func (s SubcFile) Save(t Token) error {
	// ===============================
	// read-modify-write on a file every provider shares, so the lock covers
	// the whole sequence and not just the write
	storeMu.Lock()
	defer storeMu.Unlock()

	// ================================================
	// no file yet is the ordinary first-login case; anything else means we
	// would be overwriting a document we failed to understand
	f, err := readSubcStore(s.path())
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if f.Credentials == nil {
		f.Credentials = map[string]storedCred{}
	}

	// ===============================
	// the row we are about to write, stamped so a human can see how old it is
	c := storedCred{
		AccessToken:  t.AccessToken,
		RefreshToken: t.RefreshToken,
		IDToken:      t.IDToken,
		AccountID:    t.AccountID,
		Scopes:       t.Scopes,
		Plan:         t.Plan,
		UpdatedAt:    time.Now().UTC().Format(time.RFC3339),
	}

	// ===============================
	// only record an expiry we actually have; a zero time would land as a
	// credential that reads as long dead
	if !t.Expires.IsZero() {
		c.ExpiresAt = t.Expires.Unix()
	}

	// ================================================
	// replacing one key and writing the whole document back is what keeps the
	// other providers' rows intact
	f.Version = 1
	f.Credentials[s.Key] = c
	return writeJSONAtomic(s.path(), f)
}

// =============================================================================
//  SubcFile.Forget - signs this provider out, leaving the others signed in
// =============================================================================

// Forget removes this provider's entry. Removing an entry that is not there is
// not an error: the caller's intent is "be signed out", and it already is.
func (s SubcFile) Forget() error {
	// ===============================
	// read-modify-write on the shared file again
	storeMu.Lock()
	defer storeMu.Unlock()

	// ================================================
	// with no file there is nothing to sign out of, and that is exactly what
	// the caller wanted
	f, err := readSubcStore(s.path())
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		return err
	}

	// ===============================
	// no row for this provider means the work is already done, and rewriting
	// the file would only risk the other providers' rows for nothing
	if _, ok := f.Credentials[s.Key]; !ok {
		return nil
	}

	// ===============================
	// dropping one key and writing the rest back
	delete(f.Credentials, s.Key)
	return writeJSONAtomic(s.path(), f)
}

// =============================================================================
//  SubcFile.Has - the yes/no answer the status and sign-in commands ask for
// =============================================================================

// Has reports whether an entry exists, without loading it.
func (s SubcFile) Has() bool {
	// ===============================
	// any error at all, missing row or unreadable file, means we cannot claim
	// the user is signed in here
	_, err := s.Load()
	return err == nil
}

// =============================================================================
//  SubcFile.path - the shared file's location on this machine
// =============================================================================

func (s SubcFile) path() string { return SubcStorePath(s.Path) }

// =============================================================================
//  readSubcStore - the whole document, with an absent file reported as such
// =============================================================================

func readSubcStore(path string) (subcStoreFile, error) {
	// ===============================
	// declared up front so the not-found path still returns a usable value
	var f subcStoreFile

	// ================================================
	// no file means nobody has ever signed in through this server, which the
	// callers treat as an empty store rather than a fault
	buf, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return f, ErrNotFound
		}
		return f, err
	}

	// ===============================
	// a corrupt file is reported rather than silently replaced, because
	// overwriting it would destroy every provider's credential at once
	if err := json.Unmarshal(buf, &f); err != nil {
		return f, err
	}

	// ===============================
	// a document with no credentials block still has to be writable, so the
	// map is never handed back nil
	if f.Credentials == nil {
		f.Credentials = map[string]storedCred{}
	}
	return f, nil
}
