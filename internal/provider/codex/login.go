// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/codex/login.go
// Purpose       : Interactive ChatGPT sign-in, from descriptor through storage
// =============================================================================

package codex

import (
	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/credstore"
	"github.com/idrak/subc/internal/oauth"
)

// =============================================================================
//  authorize constants - the fixed half of OpenAI's client registration
// =============================================================================

// These are OpenAI's public client registration for the Codex CLI. The client
// id identifies the application, not the user; the redirect URI is fixed by
// that registration, which is why the callback port cannot be chosen freely.
const (
	// ===============================
	// where the user's browser is sent to consent
	authorizeURL = "https://auth.openai.com/oauth/authorize"

	// ===============================
	// redirectURI must match the registered value exactly.
	redirectURI = "http://localhost:1455/auth/callback"
)

// =============================================================================
//  authScopes - what the sign-in asks the user to grant
// =============================================================================

// offline_access is the one that matters: without it there is no refresh token
// and the credential dies with the first access token.
var authScopes = []string{"openid", "profile", "email", "offline_access"}

// =============================================================================
//  AuthDescriptor - everything the generic OAuth flow needs to sign a user in
// =============================================================================

// AuthDescriptor describes the ChatGPT sign-in flow.
func (p *Provider) AuthDescriptor() *oauth.Descriptor {
	// ===============================
	// nil is how this adapter tells the sign-in surface it has nothing to
	// offer, which is the case once a key was configured outright
	if p.opts.APIKey != "" {
		return nil // an explicit key needs no interactive sign-in
	}

	// ===============================
	// the extras and the form encoding below are copied from the Codex CLI's
	// own flow; the authorize endpoint refuses the request without them
	return &oauth.Descriptor{
		Provider:     p.Name(),
		DisplayName:  "ChatGPT (OpenAI)",
		ClientID:     oauthClientID,
		AuthorizeURL: authorizeURL,
		TokenURL:     oauthTokenURL,
		Redirect:     redirectURI,
		Scopes:       authScopes,
		ExtraAuth: map[string]string{
			// Requested by the CLI so the returned id_token carries the
			// account id this server has to echo back on every call.
			"id_token_add_organizations": "true",
			"codex_cli_simplified_flow":  "true",
		},
		FormEncoded: true,
		ParseToken:  parseCodexToken,
		Hint:        "Sign in with the ChatGPT account whose subscription you want to use.",
	}
}

// =============================================================================
//  parseCodexToken - reads the account identity out of the token response
// =============================================================================

// parseCodexToken reads the standard fields and then lifts the account id and
// plan out of the id_token, which is where OpenAI puts them.
func parseCodexToken(raw []byte) (credstore.Token, error) {
	// ===============================
	// the ordinary OAuth fields first; anything wrong here is a protocol
	// failure rather than something specific to ChatGPT
	tok, err := oauth.ParseStandardToken(raw)
	if err != nil {
		return credstore.Token{}, err
	}

	// ===============================
	// the account id is not a token field: it is a claim, and the ChatGPT
	// backend rejects a call that does not echo it back
	if tok.IDToken != "" {
		if account, plan := credstore.IDTokenAccount(tok.IDToken); account != "" || plan != "" {
			tok.AccountID = account
			tok.Plan = plan
		}
	}
	return tok, nil
}

// =============================================================================
//  SaveToken - persists a freshly signed-in credential
// =============================================================================

// SaveToken writes the credential into this server's own store and makes the
// running server pick it up on the next request.
func (p *Provider) SaveToken(tok credstore.Token) error {
	// ===============================
	// written only to the file this server owns, never over the Codex CLI's
	if err := p.own.Save(tok); err != nil {
		return err
	}

	// ===============================
	// without this the process keeps serving the credential it cached at
	// startup and the sign-in appears to have done nothing
	p.store.Invalidate()
	return nil
}

// =============================================================================
//  Forget - signs out of this server without disturbing the vendor CLI
// =============================================================================

// Forget removes only the credential this server owns. A credential the Codex
// CLI wrote is that CLI's to manage, and deleting it would break it.
func (p *Provider) Forget() error {
	if err := p.own.Forget(); err != nil {
		return err
	}

	// ===============================
	// the cached token has to go too, or the next turn still succeeds and the
	// sign-out looks ignored
	p.store.Invalidate()
	return nil
}

// =============================================================================
//  CredentialSource - which file the live credential is actually coming from
// =============================================================================

// The chain has two sources, so an operator debugging a stale login has
// to be told which of them won.
func (p *Provider) CredentialSource() string { return p.store.Describe() }

// =============================================================================
//  PeekCredential - what is stored, without spending a refresh to find out
// =============================================================================

// PeekCredential reports the stored credential without refreshing it.
func (p *Provider) PeekCredential() (credstore.Token, error) {
	// ===============================
	// a configured key never reached the store, so it has to be reported from
	// the options or the status page would show no credential at all
	if p.opts.APIKey != "" {
		return credstore.Token{AccessToken: p.opts.APIKey, Plan: "api_key"}, nil
	}
	return p.store.Peek()
}
