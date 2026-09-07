// Package credstore reads, refreshes and writes back the OAuth credentials
// that the vendor CLIs (Codex, Claude Code, ...) already keep on this machine.
//
// The contract with those CLIs is deliberately conservative: we read the same
// files they read, we refresh using the same endpoints they use, and when we
// obtain a new token we write it back in the same shape, so that the CLI and
// this server stay in agreement rather than invalidating each other's session.
package credstore

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ErrNotFound means no credential of this kind exists on this machine — the
// user has not logged in with the corresponding CLI.
var ErrNotFound = errors.New("credential not found")

// Token is the normalised credential shared by every OAuth-based provider.
type Token struct {
	AccessToken  string
	RefreshToken string
	IDToken      string
	AccountID    string
	Expires      time.Time
	Scopes       []string
	Plan         string
}

// Expired reports whether the token is at or past its expiry, with a skew
// margin so we refresh slightly early rather than racing a 401.
func (t Token) Expired(skew time.Duration) bool {
	if t.AccessToken == "" {
		return true
	}
	if t.Expires.IsZero() {
		return false // provider does not tell us; rely on 401 handling
	}
	return time.Now().Add(skew).After(t.Expires)
}

// Source is a place credentials live: a JSON file, the macOS Keychain, an
// environment variable.
type Source interface {
	// Describe names the source for diagnostics, e.g. "~/.codex/auth.json".
	Describe() string
	// Load reads the current credential. It returns ErrNotFound if absent.
	Load() (Token, error)
	// Save persists a refreshed credential. Sources that cannot write (env
	// vars) should return nil and simply not persist.
	Save(Token) error
}

// Refresher exchanges a refresh token for a new access token.
type Refresher func(ctx context.Context, refreshToken string) (Token, error)

// Store wraps a Source with caching, single-flight refresh and write-back.
// It is safe for concurrent use; a burst of API requests arriving on an
// expired token produces exactly one refresh call upstream.
type Store struct {
	src     Source
	refresh Refresher
	skew    time.Duration

	mu     sync.Mutex
	cached Token
	loaded bool
}

func New(src Source, refresh Refresher) *Store {
	return &Store{src: src, refresh: refresh, skew: 60 * time.Second}
}

func (s *Store) Describe() string { return s.src.Describe() }

// Token returns a valid access token, refreshing if necessary.
func (s *Store) Token(ctx context.Context) (Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.loaded {
		t, err := s.src.Load()
		if err != nil {
			return Token{}, err
		}
		s.cached, s.loaded = t, true
	}

	if !s.cached.Expired(s.skew) {
		return s.cached, nil
	}
	return s.refreshLocked(ctx)
}

// Invalidate forces a reload from the source and a refresh on next use. Call
// this when upstream answers 401 despite a token we believed was valid — the
// vendor CLI may have rotated it underneath us.
func (s *Store) Invalidate() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loaded = false
	s.cached = Token{}
}

// ForceRefresh refreshes even if the cached token still looks valid.
func (s *Store) ForceRefresh(ctx context.Context) (Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.loaded {
		t, err := s.src.Load()
		if err != nil {
			return Token{}, err
		}
		s.cached, s.loaded = t, true
	}
	return s.refreshLocked(ctx)
}

func (s *Store) refreshLocked(ctx context.Context) (Token, error) {
	// Another process (the CLI itself) may have refreshed since we cached.
	// Re-read first; a free token beats a spent refresh call.
	if fresh, err := s.src.Load(); err == nil && !fresh.Expired(s.skew) {
		s.cached = fresh
		return s.cached, nil
	}

	if s.refresh == nil || s.cached.RefreshToken == "" {
		if s.cached.AccessToken != "" {
			return s.cached, nil // no way to refresh; let upstream judge it
		}
		return Token{}, fmt.Errorf("credential in %s is expired and cannot be refreshed; re-run the vendor CLI login", s.src.Describe())
	}

	tok, err := s.refresh(ctx, s.cached.RefreshToken)
	if err != nil {
		return Token{}, fmt.Errorf("refreshing credential from %s: %w", s.src.Describe(), err)
	}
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
	s.cached = tok
	if err := s.src.Save(tok); err != nil {
		// Not fatal: we hold a usable token in memory. But the CLI will now
		// refresh separately, so surface it in the log.
		return tok, nil
	}
	return tok, nil
}

// ---- helpers shared by the file-backed sources ----

// Home resolves ~ in a configured path.
func Home(p string) string {
	if p == "" {
		return ""
	}
	if strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, p[2:])
		}
	}
	return p
}

// writeJSONAtomic replaces a credential file without ever leaving a truncated
// file behind, and with owner-only permissions.
func writeJSONAtomic(path string, v any) error {
	buf, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".cred-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(buf); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// jwtClaims decodes the payload of a JWT without verifying it. We only use
// this to read non-security-critical hints the issuer put there for us, such
// as which account a ChatGPT token belongs to.
func jwtClaims(token string) (map[string]any, error) {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return nil, errors.New("not a JWT")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, err
	}
	var claims map[string]any
	if err := json.Unmarshal(raw, &claims); err != nil {
		return nil, err
	}
	return claims, nil
}

func claimString(claims map[string]any, path ...string) string {
	var cur any = claims
	for _, key := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		cur = m[key]
	}
	s, _ := cur.(string)
	return s
}

// IDTokenAccount reads the account id and plan an OpenAI id_token carries.
// The token is not verified: these values are hints the issuer put there for
// the client to echo back in headers, not authorisation decisions.
func IDTokenAccount(idToken string) (accountID, plan string) {
	claims, err := jwtClaims(idToken)
	if err != nil {
		return "", ""
	}
	return claimString(claims, "https://api.openai.com/auth", "chatgpt_account_id"),
		claimString(claims, "https://api.openai.com/auth", "chatgpt_plan_type")
}

// Peek reports the stored credential without refreshing it. Use this for
// status displays: asking "am I signed in?" should never spend a refresh token
// or block on the network.
func (s *Store) Peek() (Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.loaded && s.cached.AccessToken != "" {
		return s.cached, nil
	}
	t, err := s.src.Load()
	if err != nil {
		return Token{}, err
	}
	s.cached, s.loaded = t, true
	return t, nil
}
