package credstore

import (
	"encoding/json"
	"errors"
	"os"
	"time"
)

// anthropicCredFile mirrors ~/.claude/.credentials.json.
type anthropicCredFile struct {
	OAuth *anthropicOAuth `json:"claudeAiOauth,omitempty"`
}

type anthropicOAuth struct {
	AccessToken      string   `json:"accessToken"`
	RefreshToken     string   `json:"refreshToken"`
	ExpiresAt        int64    `json:"expiresAt"` // unix milliseconds
	Scopes           []string `json:"scopes,omitempty"`
	SubscriptionType string   `json:"subscriptionType,omitempty"`
}

func (a anthropicOAuth) toToken() Token {
	t := Token{
		AccessToken:  a.AccessToken,
		RefreshToken: a.RefreshToken,
		Scopes:       a.Scopes,
		Plan:         a.SubscriptionType,
	}
	if a.ExpiresAt > 0 {
		t.Expires = time.UnixMilli(a.ExpiresAt)
	}
	return t
}

func fromToken(t Token) anthropicCredFile {
	o := &anthropicOAuth{
		AccessToken:      t.AccessToken,
		RefreshToken:     t.RefreshToken,
		Scopes:           t.Scopes,
		SubscriptionType: t.Plan,
	}
	if !t.Expires.IsZero() {
		o.ExpiresAt = t.Expires.UnixMilli()
	}
	return anthropicCredFile{OAuth: o}
}

// AnthropicFile is the credential written by `claude login` on platforms that
// keep it on disk (Linux, and macOS when the Keychain is unavailable).
type AnthropicFile struct {
	Path string
}

func (a AnthropicFile) path() string {
	if a.Path != "" {
		return Home(a.Path)
	}
	if h := os.Getenv("CLAUDE_CONFIG_DIR"); h != "" {
		return Home(h) + "/.credentials.json"
	}
	return Home("~/.claude/.credentials.json")
}

func (a AnthropicFile) Describe() string { return a.path() }

func (a AnthropicFile) Load() (Token, error) {
	buf, err := os.ReadFile(a.path())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Token{}, ErrNotFound
		}
		return Token{}, err
	}
	var f anthropicCredFile
	if err := json.Unmarshal(buf, &f); err != nil {
		return Token{}, err
	}
	if f.OAuth == nil || f.OAuth.AccessToken == "" {
		return Token{}, ErrNotFound
	}
	return f.OAuth.toToken(), nil
}

func (a AnthropicFile) Save(t Token) error {
	return writeJSONAtomic(a.path(), fromToken(t))
}

// AnthropicKeychain reads the credential Claude Code stores in the macOS
// login Keychain. On other platforms Load always reports ErrNotFound.
type AnthropicKeychain struct {
	// Service defaults to "Claude Code-credentials".
	Service string
}

func (k AnthropicKeychain) service() string {
	if k.Service != "" {
		return k.Service
	}
	return "Claude Code-credentials"
}

func (k AnthropicKeychain) Describe() string { return "macOS Keychain: " + k.service() }

func (k AnthropicKeychain) Load() (Token, error) {
	raw, err := keychainGet(k.service())
	if err != nil {
		return Token{}, err
	}
	var f anthropicCredFile
	if err := json.Unmarshal([]byte(raw), &f); err != nil {
		return Token{}, err
	}
	if f.OAuth == nil || f.OAuth.AccessToken == "" {
		return Token{}, ErrNotFound
	}
	return f.OAuth.toToken(), nil
}

func (k AnthropicKeychain) Save(t Token) error {
	buf, err := json.Marshal(fromToken(t))
	if err != nil {
		return err
	}
	return keychainSet(k.service(), string(buf))
}

// Chain tries each source in order and uses the first that yields a
// credential. Save goes back to whichever source Load succeeded from, so a
// refresh never migrates the user's credential between stores.
type Chain struct {
	Sources []Source

	chosen Source
}

func (c *Chain) Describe() string {
	if c.chosen != nil {
		return c.chosen.Describe()
	}
	names := make([]string, 0, len(c.Sources))
	for _, s := range c.Sources {
		names = append(names, s.Describe())
	}
	return "one of: " + joinComma(names)
}

func (c *Chain) Load() (Token, error) {
	var firstErr error
	for _, s := range c.Sources {
		t, err := s.Load()
		if err == nil {
			c.chosen = s
			return t, nil
		}
		if !errors.Is(err, ErrNotFound) && firstErr == nil {
			firstErr = err
		}
	}
	if firstErr != nil {
		return Token{}, firstErr
	}
	return Token{}, ErrNotFound
}

func (c *Chain) Save(t Token) error {
	if c.chosen != nil {
		return c.chosen.Save(t)
	}
	return errors.New("no credential source selected")
}

func joinComma(s []string) string {
	out := ""
	for i, v := range s {
		if i > 0 {
			out += ", "
		}
		out += v
	}
	return out
}
