package anthropic

import (
	"encoding/json"

	"github.com/idrak/subc/internal/credstore"
	"github.com/idrak/subc/internal/oauth"
)

// Anthropic's public client registration for Claude Code. The loopback
// redirect is used when a browser is available on this machine; the console
// redirect is the fallback where the user copies the code back by hand.
const (
	authorizeURL   = "https://claude.ai/oauth/authorize"
	redirectURI    = "http://localhost:54545/callback"
	manualRedirect = "https://console.anthropic.com/oauth/code/callback"
)

var authScopes = []string{"org:create_api_key", "user:profile", "user:inference"}

func (p *Provider) AuthDescriptor() *oauth.Descriptor {
	if p.opts.APIKey != "" {
		return nil
	}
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

// parseClaudeToken reads the standard fields, then the subscription type where
// the response carries it, so the plan can be shown in the status output.
func parseClaudeToken(raw []byte) (credstore.Token, error) {
	tok, err := oauth.ParseStandardToken(raw)
	if err != nil {
		return credstore.Token{}, err
	}
	var extra struct {
		SubscriptionType string `json:"subscription_type"`
		Account          *struct {
			SubscriptionType string `json:"subscription_type"`
		} `json:"account"`
	}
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

func (p *Provider) SaveToken(tok credstore.Token) error {
	if err := p.own.Save(tok); err != nil {
		return err
	}
	p.store.Invalidate()
	return nil
}

// Forget removes only this server's own credential; Claude Code's Keychain
// item and dotfile belong to that CLI and are left alone.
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
