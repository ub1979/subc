// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/credstore/codex.go
// Purpose       : The credential `codex login` leaves in auth.json, as a Source
// =============================================================================

package credstore

import (
	// ===============================
	// standard library
	"encoding/json"
	"errors"
	"os"
	"time"
)

// =============================================================================
//  codexAuthFile - the document the Codex CLI owns, modelled only in part
// =============================================================================

// codexAuthFile mirrors the on-disk shape of ~/.codex/auth.json as written by
// the Codex CLI. Unknown fields are preserved on write via raw so that we do
// not destroy settings we do not model.
type codexAuthFile struct {
	// ================================================
	// a pointer, because the CLI writes an explicit null here and we have to
	// tell that apart from the key being absent
	OpenAIAPIKey *string `json:"OPENAI_API_KEY"`

	// ================================================
	// the OAuth half of the file, absent when the user signed in with a key
	Tokens *codexTokens `json:"tokens,omitempty"`

	// ================================================
	// the CLI's own timestamp, and our only clue to expiry when the access
	// token is opaque
	LastRefresh string `json:"last_refresh,omitempty"`
}

// =============================================================================
//  codexTokens - the OAuth block, under the field names the CLI writes
// =============================================================================

type codexTokens struct {
	// ================================================
	// the id_token is kept because the account id and plan are read out of it
	IDToken string `json:"id_token"`

	// ================================================
	// the two halves of the OAuth credential
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`

	// ================================================
	// older CLI versions never wrote this, so it is a fallback rather than the
	// source of truth
	AccountID string `json:"account_id,omitempty"`
}

// =============================================================================
//  CodexFile - the Codex CLI's own credential, read and written in place
// =============================================================================

// CodexFile is the credential written by `codex login`.
type CodexFile struct {
	// ================================================
	// an explicit override for tests and unusual installs

	// Path defaults to $CODEX_HOME/auth.json, else ~/.codex/auth.json.
	Path string
}

// =============================================================================
//  CodexFile.Describe - names the file, so a failure says where to look
// =============================================================================

func (c CodexFile) Describe() string { return c.path() }

// =============================================================================
//  CodexFile.Load - reads whatever `codex login` last wrote
// =============================================================================

func (c CodexFile) Load() (Token, error) {
	// ===============================
	// reading the vendor's own file, never a copy of it
	buf, err := os.ReadFile(c.path())

	// ================================================
	// a missing file means the user never signed in with Codex, which the
	// Chain must be able to skip past; anything else is a real fault
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Token{}, ErrNotFound
		}
		return Token{}, err
	}

	// ===============================
	// decoding into the vendor's shape rather than ours
	var f codexAuthFile
	if err := json.Unmarshal(buf, &f); err != nil {
		return Token{}, err
	}

	// ================================================
	// A plain API key in this file wins: it is what the CLI itself prefers,
	// and it needs no refresh machinery.
	if f.OpenAIAPIKey != nil && *f.OpenAIAPIKey != "" {
		return Token{AccessToken: *f.OpenAIAPIKey, Plan: "api_key"}, nil
	}

	// ================================================
	// the file survives a logout with the block emptied, so a present file is
	// not by itself a credential
	if f.Tokens == nil || f.Tokens.AccessToken == "" {
		return Token{}, ErrNotFound
	}

	// ===============================
	// what the file states, before the id_token is allowed to correct it
	tok := Token{
		AccessToken:  f.Tokens.AccessToken,
		RefreshToken: f.Tokens.RefreshToken,
		IDToken:      f.Tokens.IDToken,
		AccountID:    f.Tokens.AccountID,
	}

	// ================================================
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

	// ================================================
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

// =============================================================================
//  CodexFile.Save - writes a refreshed credential back for the CLI to use
// =============================================================================

func (c CodexFile) Save(t Token) error {
	// ===============================
	// one path, used for both the read-back and the write
	path := c.path()

	// ================================================
	// Merge into whatever is on disk so unmodelled keys survive.
	existing := map[string]json.RawMessage{}
	if buf, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(buf, &existing)
	}

	// ===============================
	// the block we do own, rebuilt from the credential we now hold
	tokens := codexTokens{
		IDToken:      t.IDToken,
		AccessToken:  t.AccessToken,
		RefreshToken: t.RefreshToken,
		AccountID:    t.AccountID,
	}

	// ================================================
	// without the id_token the CLI loses the account id it sends in headers,
	// so an omitted one is recovered from what is already on disk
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

	// ===============================
	// encoding our block on its own, so the untouched keys stay raw
	enc, err := json.Marshal(tokens)
	if err != nil {
		return err
	}
	existing["tokens"] = enc

	// ===============================
	// the CLI dates expiry from this stamp when the access token is opaque,
	// so it has to move with the refresh or the CLI will renew immediately
	existing["last_refresh"] = json.RawMessage(`"` + time.Now().UTC().Format(time.RFC3339) + `"`)

	// ===============================
	// the CLI expects the key to be present even when unset, so a file it has
	// never written still parses on its side
	if _, ok := existing["OPENAI_API_KEY"]; !ok {
		existing["OPENAI_API_KEY"] = json.RawMessage("null")
	}

	// ===============================
	// atomic, because the Codex CLI may be reading this file right now
	return writeJSONAtomic(path, existing)
}

// =============================================================================
//  CodexFile.path - where the Codex CLI keeps auth.json on this machine
// =============================================================================

func (c CodexFile) path() string {
	// ===============================
	// an explicit setting always wins, so a test or an odd install can point
	// somewhere else
	if c.Path != "" {
		return Home(c.Path)
	}

	// ===============================
	// the CLI relocates its whole config directory on this variable, so we
	// have to follow it or we read a file nobody writes
	if h := os.Getenv("CODEX_HOME"); h != "" {
		return Home(h) + "/auth.json"
	}

	// ===============================
	// the vendor's default location
	return Home("~/.codex/auth.json")
}

// =============================================================================
//  jwtExpiry - when an access token says it dies, zero if it says nothing
// =============================================================================

// jwtExpiry reads the exp claim, returning zero if the token is opaque.
func jwtExpiry(token string) time.Time {
	// ===============================
	// opening the token to see whether it dates itself
	claims, err := jwtClaims(token)

	// ===============================
	// an opaque token carries no expiry, and the caller falls back to the
	// file's last_refresh stamp
	if err != nil {
		return time.Time{}
	}

	// ===============================
	// exp arrives as a JSON number; anything else means the issuer did not
	// state a lifetime we can use
	exp, ok := claims["exp"].(float64)
	if !ok {
		return time.Time{}
	}

	// ===============================
	// exp is unix seconds by the JWT specification
	return time.Unix(int64(exp), 0)
}
