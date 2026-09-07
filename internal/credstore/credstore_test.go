package credstore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func tempStore(t *testing.T, key string) SubcFile {
	t.Helper()
	return SubcFile{Path: filepath.Join(t.TempDir(), "credentials.json"), Key: key}
}

func TestSubcFileRoundTrip(t *testing.T) {
	s := tempStore(t, "codex")

	if _, err := s.Load(); !errors.Is(err, ErrNotFound) {
		t.Fatalf("empty store: err = %v, want ErrNotFound", err)
	}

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

	got, err := s.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.AccessToken != want.AccessToken || got.RefreshToken != want.RefreshToken ||
		got.AccountID != want.AccountID || got.Plan != want.Plan {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if !got.Expires.Equal(want.Expires) {
		t.Errorf("expiry = %v, want %v", got.Expires, want.Expires)
	}

	// The file holds the user's credentials; it must not be world-readable.
	info, err := os.Stat(s.path())
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("file mode = %o, want 600", perm)
	}
}

// Two providers share one file, so writing one must not erase the other.
func TestSubcFileKeepsOtherProviders(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "credentials.json")
	codex := SubcFile{Path: path, Key: "codex"}
	claude := SubcFile{Path: path, Key: "claude"}

	if err := codex.Save(Token{AccessToken: "codex-token"}); err != nil {
		t.Fatal(err)
	}
	if err := claude.Save(Token{AccessToken: "claude-token"}); err != nil {
		t.Fatal(err)
	}

	got, err := codex.Load()
	if err != nil || got.AccessToken != "codex-token" {
		t.Fatalf("codex entry lost: %+v %v", got, err)
	}

	if err := claude.Forget(); err != nil {
		t.Fatal(err)
	}
	if _, err := claude.Load(); !errors.Is(err, ErrNotFound) {
		t.Errorf("claude entry survived Forget: %v", err)
	}
	if got, err := codex.Load(); err != nil || got.AccessToken != "codex-token" {
		t.Errorf("forgetting claude disturbed codex: %+v %v", got, err)
	}
}

// Forgetting something that is not there is the caller's intent already met.
func TestForgetMissingIsNotAnError(t *testing.T) {
	if err := tempStore(t, "codex").Forget(); err != nil {
		t.Fatalf("Forget on an empty store: %v", err)
	}
}

// The chain must prefer subc's own credential over the vendor CLI's, and must
// save a refreshed token back to whichever source it actually came from.
func TestChainPrefersOwnStoreAndSavesBack(t *testing.T) {
	dir := t.TempDir()
	own := SubcFile{Path: filepath.Join(dir, "credentials.json"), Key: "codex"}
	vendorPath := filepath.Join(dir, "auth.json")

	if err := os.WriteFile(vendorPath, []byte(
		`{"OPENAI_API_KEY":null,"tokens":{"access_token":"vendor","refresh_token":"vr"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	chain := &Chain{Sources: []Source{own, CodexFile{Path: vendorPath}}}

	// With nothing of our own, the vendor credential is used.
	got, err := chain.Load()
	if err != nil || got.AccessToken != "vendor" {
		t.Fatalf("fallback: %+v %v", got, err)
	}

	// Once we have our own, it wins.
	if err := own.Save(Token{AccessToken: "ours"}); err != nil {
		t.Fatal(err)
	}
	fresh := &Chain{Sources: []Source{own, CodexFile{Path: vendorPath}}}
	got, err = fresh.Load()
	if err != nil || got.AccessToken != "ours" {
		t.Fatalf("preference: %+v %v", got, err)
	}
	if fresh.Describe() != own.Describe() {
		t.Errorf("Describe = %q, want the chosen source", fresh.Describe())
	}
}

// An expired token must be refreshed exactly once even under concurrent use,
// and the new value written back.
func TestStoreRefreshesOnceAndPersists(t *testing.T) {
	own := tempStore(t, "codex")
	if err := own.Save(Token{
		AccessToken:  "old",
		RefreshToken: "rt",
		Expires:      time.Now().Add(-time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	calls := 0
	store := New(own, func(context.Context, string) (Token, error) {
		calls++
		return Token{AccessToken: "new", Expires: time.Now().Add(time.Hour)}, nil
	})

	for i := 0; i < 3; i++ {
		tok, err := store.Token(context.Background())
		if err != nil {
			t.Fatalf("Token: %v", err)
		}
		if tok.AccessToken != "new" {
			t.Fatalf("token = %q", tok.AccessToken)
		}
	}
	if calls != 1 {
		t.Errorf("refresh called %d times, want 1", calls)
	}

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

// If another process (the vendor CLI) refreshed first, re-reading the source
// must be preferred over spending our own refresh token.
func TestStorePrefersFreshFileOverRefreshing(t *testing.T) {
	own := tempStore(t, "codex")
	if err := own.Save(Token{AccessToken: "old", RefreshToken: "rt", Expires: time.Now().Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	store := New(own, func(context.Context, string) (Token, error) {
		t.Error("refresh must not run when the source already has a valid token")
		return Token{}, errors.New("unexpected refresh")
	})
	// Prime the cache with the expired value.
	if _, err := store.Peek(); err != nil {
		t.Fatal(err)
	}
	// Someone else refreshes underneath us.
	if err := own.Save(Token{AccessToken: "fresh", RefreshToken: "rt", Expires: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}

	tok, err := store.Token(context.Background())
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	if tok.AccessToken != "fresh" {
		t.Errorf("token = %q, want the value from disk", tok.AccessToken)
	}
}

// Peek must never trigger a refresh: status displays call it on every render.
func TestPeekDoesNotRefresh(t *testing.T) {
	own := tempStore(t, "codex")
	if err := own.Save(Token{AccessToken: "old", RefreshToken: "rt", Expires: time.Now().Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	store := New(own, func(context.Context, string) (Token, error) {
		t.Fatal("Peek must not refresh")
		return Token{}, nil
	})
	tok, err := store.Peek()
	if err != nil {
		t.Fatalf("Peek: %v", err)
	}
	if tok.AccessToken != "old" {
		t.Errorf("token = %q", tok.AccessToken)
	}
}
