package codex

import (
	"github.com/idrak/subc/internal/credstore"
	"github.com/idrak/subc/internal/oauth"
)

// These are OpenAI's public client registration for the Codex CLI. The client
// id identifies the application, not the user; the redirect URI is fixed by
// that registration, which is why the callback port cannot be chosen freely.
const (
	authorizeURL = "https://auth.openai.com/oauth/authorize"
	// redirectURI must match the registered value exactly.
	redirectURI = "http://localhost:1455/auth/callback"
)

var authScopes = []string{"openid", "profile", "email", "offline_access"}

// AuthDescriptor describes the ChatGPT sign-in flow.
func (p *Provider) AuthDescriptor() *oauth.Descriptor {
	if p.opts.APIKey != "" {
		return nil // an explicit key needs no interactive sign-in
	}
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

// parseCodexToken reads the standard fields and then lifts the account id and
// plan out of the id_token, which is where OpenAI puts them.
func parseCodexToken(raw []byte) (credstore.Token, error) {
	tok, err := oauth.ParseStandardToken(raw)
	if err != nil {
		return credstore.Token{}, err
	}
	if tok.IDToken != "" {
		if account, plan := credstore.IDTokenAccount(tok.IDToken); account != "" || plan != "" {
			tok.AccountID = account
			tok.Plan = plan
		}
	}
	return tok, nil
}

// SaveToken writes the credential into this server's own store and makes the
// running server pick it up on the next request.
func (p *Provider) SaveToken(tok credstore.Token) error {
	if err := p.own.Save(tok); err != nil {
		return err
	}
	p.store.Invalidate()
	return nil
}

// Forget removes only the credential this server owns. A credential the Codex
// CLI wrote is that CLI's to manage, and deleting it would break it.
func (p *Provider) Forget() error {
	if err := p.own.Forget(); err != nil {
		return err
	}
	p.store.Invalidate()
	return nil
}

func (p *Provider) CredentialSource() string { return p.store.Describe() }

// PeekCredential reports the stored credential without refreshing it.
func (p *Provider) PeekCredential() (credstore.Token, error) {
	if p.opts.APIKey != "" {
		return credstore.Token{AccessToken: p.opts.APIKey, Plan: "api_key"}, nil
	}
	return p.store.Peek()
}
