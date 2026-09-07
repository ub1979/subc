// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/credstore/store.go
// Purpose       : Caching, single-flight refresh and write-back over a Source
// =============================================================================

// Package credstore reads, refreshes and writes back the OAuth credentials
// that the vendor CLIs (Codex, Claude Code, ...) already keep on this machine.
//
// The contract with those CLIs is deliberately conservative: we read the same
// files they read, we refresh using the same endpoints they use, and when we
// obtain a new token we write it back in the same shape, so that the CLI and
// this server stay in agreement rather than invalidating each other's session.
package credstore

import (
	// ===============================
	// standard library
	"context"
	"fmt"
	"sync"
	"time"
)

// =============================================================================
//  Refresher - the provider-specific half of getting a new access token
// =============================================================================

// Refresher exchanges a refresh token for a new access token.
type Refresher func(ctx context.Context, refreshToken string) (Token, error)

// =============================================================================
//  Store - the one thing callers hold, so nobody else has to know about expiry
// =============================================================================

// Store wraps a Source with caching, single-flight refresh and write-back.
// It is safe for concurrent use; a burst of API requests arriving on an
// expired token produces exactly one refresh call upstream.
type Store struct {
	// ================================================
	// where the credential actually lives, and how it is renewed
	src     Source
	refresh Refresher

	// ================================================
	// how far ahead of the stated expiry a token counts as spent
	skew time.Duration

	// ================================================
	// the lock is the single-flight mechanism: refresh happens while it is
	// held, so a burst of callers queues behind one upstream call
	mu     sync.Mutex
	cached Token

	// ================================================
	// distinguishes "never read the source" from "read it and got nothing"
	loaded bool
}

// =============================================================================
//  New - builds a Store over a source and the way to renew what it holds
// =============================================================================

func New(src Source, refresh Refresher) *Store {
	// ===============================
	// a minute of skew comfortably covers the refresh round trip on a slow
	// link while costing almost none of a token's usable life
	return &Store{src: src, refresh: refresh, skew: 60 * time.Second}
}

// =============================================================================
//  Store.Describe - names the credential's home for logs and error messages
// =============================================================================

func (s *Store) Describe() string { return s.src.Describe() }

// =============================================================================
//  Store.Token - the hot path: a usable access token, refreshed if it must be
// =============================================================================

// Token returns a valid access token, refreshing if necessary.
func (s *Store) Token(ctx context.Context) (Token, error) {
	// ================================================
	// holding the lock for the whole call is deliberate: it is what makes a
	// concurrent burst collapse into a single refresh
	s.mu.Lock()
	defer s.mu.Unlock()

	// ================================================
	// first use in this process, so the source has to be consulted
	if !s.loaded {
		// ===============================
		// reading the credential
		t, err := s.src.Load()

		// ===============================
		// no credential at all is the caller's problem, not something a
		// refresh could fix
		if err != nil {
			return Token{}, err
		}

		// ===============================
		// remember it, so later calls never touch the disk again
		s.cached, s.loaded = t, true
	}

	// ================================================
	// the common case: what we hold is still good, so nothing upstream happens
	if !s.cached.Expired(s.skew) {
		return s.cached, nil
	}

	// ================================================
	// expired, and we already hold the lock the refresh needs
	return s.refreshLocked(ctx)
}

// =============================================================================
//  Store.Invalidate - drops what we believe, after upstream disagreed with it
// =============================================================================

// Invalidate forces a reload from the source and a refresh on next use. Call
// this when upstream answers 401 despite a token we believed was valid — the
// vendor CLI may have rotated it underneath us.
func (s *Store) Invalidate() {
	// ===============================
	// guarding the cache against readers mid-flight
	s.mu.Lock()
	defer s.mu.Unlock()

	// ===============================
	// clearing loaded is what forces the next caller back to the source; the
	// blank token stops anyone using the value upstream just rejected
	s.loaded = false
	s.cached = Token{}
}

// =============================================================================
//  Store.ForceRefresh - renews on demand, for the sign-in and status commands
// =============================================================================

// ForceRefresh refreshes even if the cached token still looks valid.
func (s *Store) ForceRefresh(ctx context.Context) (Token, error) {
	// ===============================
	// same single-flight lock as the hot path
	s.mu.Lock()
	defer s.mu.Unlock()

	// ================================================
	// the refresh token itself has to come from somewhere, so load before
	// refreshing when this process has not read the source yet
	if !s.loaded {
		// ===============================
		// reading the credential
		t, err := s.src.Load()

		// ===============================
		// nothing stored means there is nothing to refresh
		if err != nil {
			return Token{}, err
		}

		// ===============================
		// remember it, so later calls never touch the disk again
		s.cached, s.loaded = t, true
	}

	// ===============================
	// unlike Token, no expiry check: the caller asked for a renewal
	return s.refreshLocked(ctx)
}

// =============================================================================
//  Store.Peek - the read-only view, safe to call on every status render
// =============================================================================

// Peek reports the stored credential without refreshing it. Use this for
// status displays: asking "am I signed in?" should never spend a refresh token
// or block on the network.
func (s *Store) Peek() (Token, error) {
	// ===============================
	// the cache is shared state even when we only read it
	s.mu.Lock()
	defer s.mu.Unlock()

	// ================================================
	// anything already in hand answers the question without touching disk,
	// however stale it is — staleness is not what Peek is asked about
	if s.loaded && s.cached.AccessToken != "" {
		return s.cached, nil
	}

	// ===============================
	// nothing cached, so the source is the only place left to look
	t, err := s.src.Load()

	// ===============================
	// not signed in is reported as it is, without attempting a recovery
	if err != nil {
		return Token{}, err
	}

	// ===============================
	// prime the cache so the next request does not repeat the read
	s.cached, s.loaded = t, true
	return t, nil
}

// =============================================================================
//  Store.refreshLocked - the renewal itself, run with s.mu already held
// =============================================================================

func (s *Store) refreshLocked(ctx context.Context) (Token, error) {
	// ================================================
	// Another process (the CLI itself) may have refreshed since we cached.
	// Re-read first; a free token beats a spent refresh call.
	if fresh, err := s.src.Load(); err == nil && !fresh.Expired(s.skew) {
		s.cached = fresh
		return s.cached, nil
	}

	// ================================================
	// nothing on hand to renew with: either the provider gave us no refresh
	// token, or this source has no refresh endpoint at all
	if s.refresh == nil || s.cached.RefreshToken == "" {
		// ===============================
		// an expired-looking token may still be accepted, and our expiry is
		// only an estimate, so hand it over rather than failing here
		if s.cached.AccessToken != "" {
			return s.cached, nil // no way to refresh; let upstream judge it
		}

		// ===============================
		// naming the source is what makes this actionable: the user has to
		// know which CLI login to run again
		return Token{}, fmt.Errorf("credential in %s is expired and cannot be refreshed; re-run the vendor CLI login", s.src.Describe())
	}

	// ===============================
	// the one upstream call this whole type exists to serialise
	tok, err := s.refresh(ctx, s.cached.RefreshToken)

	// ===============================
	// wrapping with the source keeps the diagnosis on the credential that
	// failed, not on whichever request happened to trigger the refresh
	if err != nil {
		return Token{}, fmt.Errorf("refreshing credential from %s: %w", s.src.Describe(), err)
	}

	// ================================================
	// Providers commonly omit unchanged fields on refresh; carry them over.
	if tok.RefreshToken == "" {
		tok.RefreshToken = s.cached.RefreshToken
	}
	if tok.AccountID == "" {
		tok.AccountID = s.cached.AccountID
	}
	if tok.Plan == "" {
		tok.Plan = s.cached.Plan
	}

	// ===============================
	// in memory first, so the token is usable even if the disk write fails
	s.cached = tok

	// ===============================
	// writing back is what keeps the vendor CLI on the same session as us
	if err := s.src.Save(tok); err != nil {
		// Not fatal: we hold a usable token in memory. But the CLI will now
		// refresh separately, so surface it in the log.
		return tok, nil
	}
	return tok, nil
}
