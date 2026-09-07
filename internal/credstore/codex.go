package credstore

import (
	"encoding/json"
	"errors"
	"os"
	"time"
)

// codexAuthFile mirrors the on-disk shape of ~/.codex/auth.json as written by
// the Codex CLI. Unknown fields are preserved on write via raw so that we do
// not destroy settings we do not model.
type codexAuthFile struct {
	OpenAIAPIKey *string      `json:"OPENAI_API_KEY"`
	Tokens       *codexTokens `json:"tokens,omitempty"`
	LastRefresh  string       `json:"last_refresh,omitempty"`
}

type codexTokens struct {
	IDToken      string `json:"id_token"`
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	AccountID    string `json:"account_id,omitempty"`
}

// CodexFile is the credential written by `codex login`.
type CodexFile struct {
	// Path defaults to $CODEX_HOME/auth.json, else ~/.codex/auth.json.
	Path string
}

func (c CodexFile) path() string {
	if c.Path != "" {
		return Home(c.Path)
	}
	if h := os.Getenv("CODEX_HOME"); h != "" {
		return Home(h) + "/auth.json"
	}
	return Home("~/.codex/auth.json")
}

func (c CodexFile) Describe() string { return c.path() }

func (c CodexFile) Load() (Token, error) {
	buf, err := os.ReadFile(c.path())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Token{}, ErrNotFound
		}
		return Token{}, err
	}
	var f codexAuthFile
	if err := json.Unmarshal(buf, &f); err != nil {
		return Token{}, err
	}

	// A plain API key in this file wins: it is what the CLI itself prefers,
	// and it needs no refresh machinery.
	if f.OpenAIAPIKey != nil && *f.OpenAIAPIKey != "" {
		return Token{AccessToken: *f.OpenAIAPIKey, Plan: "api_key"}, nil
	}
	if f.Tokens == nil || f.Tokens.AccessToken == "" {
		return Token{}, ErrNotFound
	}

	tok := Token{
		AccessToken:  f.Tokens.AccessToken,
		RefreshToken: f.Tokens.RefreshToken,
		IDToken:      f.Tokens.IDToken,
		AccountID:    f.Tokens.AccountID,
	}

	// The id_token carries the account id and plan the backend expects to see
	// echoed back in headers. Prefer it over the file's own account_id, which
	// older CLI versions did not write.
	if claims, err := jwtClaims(f.Tokens.IDToken); err == nil {
		if id := claimString(claims, "https://api.openai.com/auth", "chatgpt_account_id"); id != "" {
			tok.AccountID = id
		}
		if plan := claimString(claims, "https://api.openai.com/auth", "chatgpt_plan_type"); plan != "" {
			tok.Plan = plan
		}
	}
	// Expiry comes from the access token itself when it is a JWT; otherwise
	// fall back to last_refresh + a conservative lifetime.
	tok.Expires = jwtExpiry(f.Tokens.AccessToken)
	if tok.Expires.IsZero() && f.LastRefresh != "" {
		if t, err := time.Parse(time.RFC3339, f.LastRefresh); err == nil {
			tok.Expires = t.Add(25 * time.Minute)
		}
	}
	return tok, nil
}

func (c CodexFile) Save(t Token) error {
	path := c.path()
	// Merge into whatever is on disk so unmodelled keys survive.
	existing := map[string]json.RawMessage{}
	if buf, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(buf, &existing)
	}
	tokens := codexTokens{
		IDToken:      t.IDToken,
		AccessToken:  t.AccessToken,
		RefreshToken: t.RefreshToken,
		AccountID:    t.AccountID,
	}
	if t.IDToken == "" {
		// Refresh responses often omit id_token; keep the previous one.
		var prev codexTokens
		if raw, ok := existing["tokens"]; ok {
			_ = json.Unmarshal(raw, &prev)
			tokens.IDToken = prev.IDToken
			if tokens.AccountID == "" {
				tokens.AccountID = prev.AccountID
			}
		}
	}
	enc, err := json.Marshal(tokens)
	if err != nil {
		return err
	}
	existing["tokens"] = enc
	existing["last_refresh"] = json.RawMessage(`"` + time.Now().UTC().Format(time.RFC3339) + `"`)
	if _, ok := existing["OPENAI_API_KEY"]; !ok {
		existing["OPENAI_API_KEY"] = json.RawMessage("null")
	}
	return writeJSONAtomic(path, existing)
}

// jwtExpiry reads the exp claim, returning zero if the token is opaque.
func jwtExpiry(token string) time.Time {
	claims, err := jwtClaims(token)
	if err != nil {
		return time.Time{}
	}
	exp, ok := claims["exp"].(float64)
	if !ok {
		return time.Time{}
	}
	return time.Unix(int64(exp), 0)
}
