package credstore

import (
	"encoding/json"
	"errors"
	"os"
	"sync"
	"time"
)

// SubcFile is this server's own credential store: one file holding an entry
// per provider, written when the user signs in through subc itself.
//
// It is tried before the vendor CLI files, so that a login performed here wins
// over a stale session left behind by a CLI, while a user who has only ever
// used the CLI still works with no setup.
type SubcFile struct {
	// Path defaults to ~/.config/subc/credentials.json.
	Path string
	// Key is the provider name this source reads and writes, e.g. "codex".
	Key string
}

// subcStoreFile is the on-disk shape.
type subcStoreFile struct {
	Version     int                   `json:"version"`
	Credentials map[string]storedCred `json:"credentials"`
}

type storedCred struct {
	AccessToken  string   `json:"access_token"`
	RefreshToken string   `json:"refresh_token,omitempty"`
	IDToken      string   `json:"id_token,omitempty"`
	AccountID    string   `json:"account_id,omitempty"`
	ExpiresAt    int64    `json:"expires_at,omitempty"` // unix seconds
	Scopes       []string `json:"scopes,omitempty"`
	Plan         string   `json:"plan,omitempty"`
	UpdatedAt    string   `json:"updated_at,omitempty"`
}

// storeMu serialises read-modify-write across every SubcFile instance, since
// all providers share one file.
var storeMu sync.Mutex

func SubcStorePath(override string) string {
	if override != "" {
		return Home(override)
	}
	if p := os.Getenv("SUBC_CREDENTIALS"); p != "" {
		return Home(p)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "subc-credentials.json"
	}
	return home + "/.config/subc/credentials.json"
}

func (s SubcFile) path() string { return SubcStorePath(s.Path) }

func (s SubcFile) Describe() string { return s.path() + " (" + s.Key + ")" }

func (s SubcFile) Load() (Token, error) {
	storeMu.Lock()
	defer storeMu.Unlock()

	f, err := readSubcStore(s.path())
	if err != nil {
		return Token{}, err
	}
	c, ok := f.Credentials[s.Key]
	if !ok || c.AccessToken == "" {
		return Token{}, ErrNotFound
	}
	tok := Token{
		AccessToken:  c.AccessToken,
		RefreshToken: c.RefreshToken,
		IDToken:      c.IDToken,
		AccountID:    c.AccountID,
		Scopes:       c.Scopes,
		Plan:         c.Plan,
	}
	if c.ExpiresAt > 0 {
		tok.Expires = time.Unix(c.ExpiresAt, 0)
	}
	return tok, nil
}

func (s SubcFile) Save(t Token) error {
	storeMu.Lock()
	defer storeMu.Unlock()

	f, err := readSubcStore(s.path())
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if f.Credentials == nil {
		f.Credentials = map[string]storedCred{}
	}
	c := storedCred{
		AccessToken:  t.AccessToken,
		RefreshToken: t.RefreshToken,
		IDToken:      t.IDToken,
		AccountID:    t.AccountID,
		Scopes:       t.Scopes,
		Plan:         t.Plan,
		UpdatedAt:    time.Now().UTC().Format(time.RFC3339),
	}
	if !t.Expires.IsZero() {
		c.ExpiresAt = t.Expires.Unix()
	}
	f.Version = 1
	f.Credentials[s.Key] = c
	return writeJSONAtomic(s.path(), f)
}

// Forget removes this provider's entry. Removing an entry that is not there is
// not an error: the caller's intent is "be signed out", and it already is.
func (s SubcFile) Forget() error {
	storeMu.Lock()
	defer storeMu.Unlock()

	f, err := readSubcStore(s.path())
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		return err
	}
	if _, ok := f.Credentials[s.Key]; !ok {
		return nil
	}
	delete(f.Credentials, s.Key)
	return writeJSONAtomic(s.path(), f)
}

// Has reports whether an entry exists, without loading it.
func (s SubcFile) Has() bool {
	_, err := s.Load()
	return err == nil
}

func readSubcStore(path string) (subcStoreFile, error) {
	var f subcStoreFile
	buf, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return f, ErrNotFound
		}
		return f, err
	}
	if err := json.Unmarshal(buf, &f); err != nil {
		return f, err
	}
	if f.Credentials == nil {
		f.Credentials = map[string]storedCred{}
	}
	return f, nil
}
