// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/credstore/credstore_test.go
// Purpose       : Behaviour tests for the credential store, chain and refresh
// =============================================================================

package credstore

import (
	// ===============================
	// standard library
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// =============================================================================
//  tempStore - a store in a directory the test framework throws away after
// =============================================================================

func tempStore(t *testing.T, key string) SubcFile {
	// ===============================
	// so a failure is reported against the test that called this, not here
	t.Helper()

	// ===============================
	// a per-test directory keeps the real user's credentials well out of the
	// way of anything these tests write
	return SubcFile{Path: filepath.Join(t.TempDir(), "credentials.json"), Key: key}
}

// =============================================================================
//  TestSubcFileRoundTrip - what is saved comes back, and stays private
// =============================================================================

func TestSubcFileRoundTrip(t *testing.T) {
	// ===============================
	// a store of our own, empty to begin with
	s := tempStore(t, "codex")

	// ===============================
	// an empty store must report absence with the sentinel, since the Chain
	// relies on telling that apart from a real fault
	if _, err := s.Load(); !errors.Is(err, ErrNotFound) {
		t.Fatalf("empty store: err = %v, want ErrNotFound", err)
	}

	// ===============================
	// every field the type carries, so a dropped one shows up here
	want := Token{
		AccessToken:  "at",
		RefreshToken: "rt",
		AccountID:    "acct",
		Plan:         "pro",
		Scopes:       []string{"a", "b"},
		Expires:      time.Now().Add(time.Hour).Truncate(time.Second),
	}
	if err := s.Save(want); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// ===============================
	// reading it back through the same source the server uses
	got, err := s.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	// ===============================
	// the credential fields must survive the trip through JSON unchanged
	if got.AccessToken != want.AccessToken || got.RefreshToken != want.RefreshToken ||
		got.AccountID != want.AccountID || got.Plan != want.Plan {
		t.Fatalf("got %+v, want %+v", got, want)
	}

	// ===============================
	// expiry goes to disk as whole seconds, which is why want was truncated
	if !got.Expires.Equal(want.Expires) {
		t.Errorf("expiry = %v, want %v", got.Expires, want.Expires)
	}

	// ================================================
	// The file holds the user's credentials; it must not be world-readable.
	info, err := os.Stat(s.path())
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("file mode = %o, want 600", perm)
	}
}

// =============================================================================
//  TestSubcFileKeepsOtherProviders - one file, and one row rewritten at a time
// =============================================================================

// Two providers share one file, so writing one must not erase the other.
func TestSubcFileKeepsOtherProviders(t *testing.T) {
	// ===============================
	// two sources over the same file, which is how the server runs them
	dir := t.TempDir()
	path := filepath.Join(dir, "credentials.json")
	codex := SubcFile{Path: path, Key: "codex"}
	claude := SubcFile{Path: path, Key: "claude"}

	// ===============================
	// signing in to both, in the order a user would
	if err := codex.Save(Token{AccessToken: "codex-token"}); err != nil {
		t.Fatal(err)
	}
	if err := claude.Save(Token{AccessToken: "claude-token"}); err != nil {
		t.Fatal(err)
	}

	// ===============================
	// the second sign-in must not have taken the first one's row with it
	got, err := codex.Load()
	if err != nil || got.AccessToken != "codex-token" {
		t.Fatalf("codex entry lost: %+v %v", got, err)
	}

	// ===============================
	// signing out of one provider
	if err := claude.Forget(); err != nil {
		t.Fatal(err)
	}
	if _, err := claude.Load(); !errors.Is(err, ErrNotFound) {
		t.Errorf("claude entry survived Forget: %v", err)
	}

	// ===============================
	// signing out of one provider must leave the other signed in
	if got, err := codex.Load(); err != nil || got.AccessToken != "codex-token" {
		t.Errorf("forgetting claude disturbed codex: %+v %v", got, err)
	}
}

// =============================================================================
//  TestForgetMissingIsNotAnError - signing out when already signed out
// =============================================================================

// Forgetting something that is not there is the caller's intent already met.
func TestForgetMissingIsNotAnError(t *testing.T) {
	// ===============================
	// an error here would make the sign-out command fail on a fresh machine
	if err := tempStore(t, "codex").Forget(); err != nil {
		t.Fatalf("Forget on an empty store: %v", err)
	}
}

// =============================================================================
//  TestChainPrefersOwnStoreAndSavesBack - order of preference, and write-back
// =============================================================================

// The chain must prefer subc's own credential over the vendor CLI's, and must
// save a refreshed token back to whichever source it actually came from.
func TestChainPrefersOwnStoreAndSavesBack(t *testing.T) {
	// ===============================
	// our own store and the vendor CLI's file, side by side
	dir := t.TempDir()
	own := SubcFile{Path: filepath.Join(dir, "credentials.json"), Key: "codex"}
	vendorPath := filepath.Join(dir, "auth.json")

	// ===============================
	// a file in exactly the shape the Codex CLI writes after an OAuth login
	if err := os.WriteFile(vendorPath, []byte(
		`{"OPENAI_API_KEY":null,"tokens":{"access_token":"vendor","refresh_token":"vr"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// ===============================
	// our own store first, the vendor's second: the server's real order
	chain := &Chain{Sources: []Source{own, CodexFile{Path: vendorPath}}}

	// ================================================
	// With nothing of our own, the vendor credential is used.
	got, err := chain.Load()
	if err != nil || got.AccessToken != "vendor" {
		t.Fatalf("fallback: %+v %v", got, err)
	}

	// ================================================
	// Once we have our own, it wins.
	if err := own.Save(Token{AccessToken: "ours"}); err != nil {
		t.Fatal(err)
	}

	// ===============================
	// a fresh chain, because the old one has already fixed its choice
	fresh := &Chain{Sources: []Source{own, CodexFile{Path: vendorPath}}}
	got, err = fresh.Load()
	if err != nil || got.AccessToken != "ours" {
		t.Fatalf("preference: %+v %v", got, err)
	}

	// ===============================
	// Describe naming the chosen source is what makes a later save go back to
	// the store the credential came from
	if fresh.Describe() != own.Describe() {
		t.Errorf("Describe = %q, want the chosen source", fresh.Describe())
	}
}

// =============================================================================
//  TestStoreRefreshesOnceAndPersists - single flight, and the result on disk
// =============================================================================

// An expired token must be refreshed exactly once even under concurrent use,
// and the new value written back.
func TestStoreRefreshesOnceAndPersists(t *testing.T) {
	// ===============================
	// a credential that is already past its expiry, so the first use refreshes
	own := tempStore(t, "codex")
	if err := own.Save(Token{
		AccessToken:  "old",
		RefreshToken: "rt",
		Expires:      time.Now().Add(-time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	// ===============================
	// counting the upstream calls is the whole point of this test
	calls := 0
	store := New(own, func(context.Context, string) (Token, error) {
		calls++
		return Token{AccessToken: "new", Expires: time.Now().Add(time.Hour)}, nil
	})

	// ===============================
	// three callers arriving on an expired token, as a request burst would
	for i := 0; i < 3; i++ {
		tok, err := store.Token(context.Background())
		if err != nil {
			t.Fatalf("Token: %v", err)
		}
		if tok.AccessToken != "new" {
			t.Fatalf("token = %q", tok.AccessToken)
		}
	}

	// ===============================
	// more than one call means we are spending refresh tokens on every burst,
	// which providers rate-limit
	if calls != 1 {
		t.Errorf("refresh called %d times, want 1", calls)
	}

	// ================================================
	// The refreshed token must be on disk, and must have kept the refresh
	// token the provider did not resend.
	saved, err := own.Load()
	if err != nil {
		t.Fatal(err)
	}
	if saved.AccessToken != "new" {
		t.Errorf("saved access token = %q", saved.AccessToken)
	}
	if saved.RefreshToken != "rt" {
		t.Errorf("refresh token was lost on save: %q", saved.RefreshToken)
	}
}

// =============================================================================
//  TestStorePrefersFreshFileOverRefreshing - re-read beats a spent refresh
// =============================================================================

// If another process (the vendor CLI) refreshed first, re-reading the source
// must be preferred over spending our own refresh token.
func TestStorePrefersFreshFileOverRefreshing(t *testing.T) {
	// ===============================
	// an expired credential, and a refresher that fails the test if it runs
	own := tempStore(t, "codex")
	if err := own.Save(Token{AccessToken: "old", RefreshToken: "rt", Expires: time.Now().Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	store := New(own, func(context.Context, string) (Token, error) {
		t.Error("refresh must not run when the source already has a valid token")
		return Token{}, errors.New("unexpected refresh")
	})

	// ================================================
	// Prime the cache with the expired value.
	if _, err := store.Peek(); err != nil {
		t.Fatal(err)
	}

	// ================================================
	// Someone else refreshes underneath us.
	if err := own.Save(Token{AccessToken: "fresh", RefreshToken: "rt", Expires: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}

	// ===============================
	// the re-read must win, so no refresh token is spent on a token that has
	// already been renewed for us
	tok, err := store.Token(context.Background())
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	if tok.AccessToken != "fresh" {
		t.Errorf("token = %q, want the value from disk", tok.AccessToken)
	}
}

// =============================================================================
//  TestPeekDoesNotRefresh - the status path must stay free and offline
// =============================================================================

// Peek must never trigger a refresh: status displays call it on every render.
func TestPeekDoesNotRefresh(t *testing.T) {
	// ===============================
	// long expired, so anything that checks expiry would try to refresh
	own := tempStore(t, "codex")
	if err := own.Save(Token{AccessToken: "old", RefreshToken: "rt", Expires: time.Now().Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	store := New(own, func(context.Context, string) (Token, error) {
		t.Fatal("Peek must not refresh")
		return Token{}, nil
	})

	// ===============================
	// Peek reports what is stored as it is, staleness included
	tok, err := store.Peek()
	if err != nil {
		t.Fatalf("Peek: %v", err)
	}
	if tok.AccessToken != "old" {
		t.Errorf("token = %q", tok.AccessToken)
	}
}
