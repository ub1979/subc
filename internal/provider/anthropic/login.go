// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/anthropic/login.go
// Purpose       : The Claude sign-in flow, from descriptor through stored token
// =============================================================================

package anthropic

import (
	// ===============================
	// standard library
	"encoding/json"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/credstore"
	"github.com/idrak/subc/internal/oauth"
)

// =============================================================================
//  sign-in endpoints - the registration Claude Code's flow is built around
// =============================================================================

// Anthropic's public client registration for Claude Code. The loopback
// redirect is used when a browser is available on this machine; the console
// redirect is the fallback where the user copies the code back by hand.
const (
	authorizeURL   = "https://claude.ai/oauth/authorize"
	redirectURI    = "http://localhost:54545/callback"
	manualRedirect = "https://console.anthropic.com/oauth/code/callback"
)

// =============================================================================
//  authScopes - the permissions this server asks the user to grant
// =============================================================================

// ===============================
// user:inference is the one that actually matters here; the other two come
// with the Claude Code registration and are requested so the grant matches
// what that client asks for
var authScopes = []string{"org:create_api_key", "user:profile", "user:inference"}

// =============================================================================
//  AuthDescriptor - everything the generic OAuth flow needs to sign Claude in
// =============================================================================

func (p *Provider) AuthDescriptor() *oauth.Descriptor {
	// ===============================
	// an operator running on an explicit API key has nothing to sign in to,
	// and a nil descriptor is how this provider says so
	if p.opts.APIKey != "" {
		return nil
	}

	// ===============================
	// the descriptor is data rather than behaviour, so one generic flow drives
	// every provider and only the parsing hook is provider-specific
	return &oauth.Descriptor{
		Provider:       p.Name(),
		DisplayName:    "Claude (Anthropic)",
		ClientID:       oauthClientID,
		AuthorizeURL:   authorizeURL,
		TokenURL:       oauthTokenURL,
		Redirect:       redirectURI,
		ManualRedirect: manualRedirect,
		Scopes:         authScopes,
		// The console flow hands back "code#state" as one string.
		SplitFragmentState: true,
		ParseToken:         parseClaudeToken,
		Hint:               "Sign in with the Claude account whose plan you want to use.",
	}
}

// =============================================================================
//  parseClaudeToken - decodes the token response, keeping the plan if it is there
// =============================================================================

// parseClaudeToken reads the standard fields, then the subscription type where
// the response carries it, so the plan can be shown in the status output.
func parseClaudeToken(raw []byte) (credstore.Token, error) {
	// ===============================
	// the standard fields are what make the token usable; without them there
	// is nothing worth keeping, whatever else the body says
	tok, err := oauth.ParseStandardToken(raw)
	if err != nil {
		return credstore.Token{}, err
	}

	// ===============================
	// the plan has been reported at both the top level and under an account
	// object depending on the flow, so both spellings are accepted
	var extra struct {
		SubscriptionType string `json:"subscription_type"`
		Account          *struct {
			SubscriptionType string `json:"subscription_type"`
		} `json:"account"`
	}

	// ===============================
	// the plan is presentation only, so a body that will not decode costs the
	// caller a label rather than the sign-in
	if err := json.Unmarshal(raw, &extra); err == nil {
		switch {
		case extra.SubscriptionType != "":
			tok.Plan = extra.SubscriptionType
		case extra.Account != nil && extra.Account.SubscriptionType != "":
			tok.Plan = extra.Account.SubscriptionType
		}
	}
	return tok, nil
}

// =============================================================================
//  SaveToken - stores a freshly granted credential in this server's own slot
// =============================================================================

func (p *Provider) SaveToken(tok credstore.Token) error {
	// ===============================
	// writing to this server's own file, never to Claude Code's, so the two
	// clients cannot invalidate each other's session
	if err := p.own.Save(tok); err != nil {
		return err
	}

	// ===============================
	// the chain has to resolve again for the new credential to be picked up,
	// since it would otherwise keep serving whatever it had cached
	p.store.Invalidate()
	return nil
}

// =============================================================================
//  Forget - signs this server out without touching the CLI's credential
// =============================================================================

// Forget removes only this server's own credential; Claude Code's Keychain
// item and dotfile belong to that CLI and are left alone.
func (p *Provider) Forget() error {
	// ===============================
	// failing to remove the file leaves the process still signed in, so the
	// cache is deliberately not cleared on that path
	if err := p.own.Forget(); err != nil {
		return err
	}

	// ===============================
	// the cached token has to go too, or requests would keep succeeding after
	// the user asked to be signed out
	p.store.Invalidate()
	return nil
}

// =============================================================================
//  CredentialSource - names which credential is in use, for status output
// =============================================================================

func (p *Provider) CredentialSource() string { return p.store.Describe() }

// =============================================================================
//  PeekCredential - the stored credential exactly as it is, expiry and all
// =============================================================================

// PeekCredential reports the stored credential without refreshing it.
func (p *Provider) PeekCredential() (credstore.Token, error) {
	// ===============================
	// an explicit key has no expiry or refresh token, so it is described in
	// the same shape with a plan that says where it came from
	if p.opts.APIKey != "" {
		return credstore.Token{AccessToken: p.opts.APIKey, Plan: "api_key"}, nil
	}

	// ===============================
	// peeking deliberately does not refresh, so status can report a credential
	// as expired instead of silently renewing it as a side effect of looking
	return p.store.Peek()
}
