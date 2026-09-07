// Package provider defines the adapter contract and the registry that routes
// a caller-facing model name to the adapter that can serve it.
package provider

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/idrak/subc/internal/core"
	"github.com/idrak/subc/internal/credstore"
	"github.com/idrak/subc/internal/oauth"
)

// Provider is one upstream subscription, e.g. a ChatGPT plan reached through
// the Codex credentials, or a Claude plan reached through Claude Code's.
type Provider interface {
	// Name is the short routing prefix, e.g. "codex".
	Name() string

	// Models lists what this provider can serve right now. Implementations
	// should be cheap and cached; the server calls this on every /v1/models.
	Models(ctx context.Context) ([]core.Model, error)

	// Chat starts a turn. It must return promptly; upstream work belongs on a
	// goroutine feeding the returned stream. Setup failures may be returned
	// either as an error or as an already-failed stream.
	Chat(ctx context.Context, req *core.Request) (core.Stream, error)

	// Health reports whether credentials are present and usable. It must not
	// spend a token of the user's quota.
	Health(ctx context.Context) error
}

// Registry resolves model names to providers.
type Registry struct {
	mu     sync.RWMutex
	order  []string
	byName map[string]Provider
	// aliases maps a caller-facing model name to "provider/upstreamModel".
	aliases map[string]string
}

func NewRegistry() *Registry {
	return &Registry{byName: map[string]Provider{}, aliases: map[string]string{}}
}

func (r *Registry) Register(p Provider) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, dup := r.byName[p.Name()]; !dup {
		r.order = append(r.order, p.Name())
	}
	r.byName[p.Name()] = p
}

// Alias maps a caller-facing name onto a target of the form "provider/model".
func (r *Registry) Alias(from, to string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.aliases[strings.ToLower(from)] = to
}

func (r *Registry) Get(name string) (Provider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.byName[name]
	return p, ok
}

// Providers returns the registered providers in registration order.
func (r *Registry) Providers() []Provider {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Provider, 0, len(r.order))
	for _, n := range r.order {
		out = append(out, r.byName[n])
	}
	return out
}

// Resolve maps a caller-facing model name to a provider and the upstream model
// name to send it. Accepted forms, in order of precedence:
//
//	"codex/gpt-5"   explicit provider prefix
//	"my-alias"      a configured alias
//	"gpt-5"         a bare name, matched against every provider's model list
func (r *Registry) Resolve(ctx context.Context, model string) (Provider, string, error) {
	name := strings.TrimSpace(model)
	if name == "" {
		return nil, "", core.Errorf(400, "missing_model", "no model specified")
	}
	// Ollama clients habitually append a tag, e.g. "gpt-5:latest".
	if i := strings.LastIndex(name, ":"); i > 0 {
		if tag := name[i+1:]; tag == "latest" {
			name = name[:i]
		}
	}

	r.mu.RLock()
	if target, ok := r.aliases[strings.ToLower(name)]; ok {
		name = target
	}
	r.mu.RUnlock()

	if pname, upstream, ok := strings.Cut(name, "/"); ok {
		p, found := r.Get(pname)
		if !found {
			return nil, "", core.Errorf(404, "unknown_provider", "no provider named %q", pname)
		}
		return p, upstream, nil
	}

	for _, p := range r.Providers() {
		models, err := p.Models(ctx)
		if err != nil {
			continue
		}
		for _, m := range models {
			if strings.EqualFold(m.ID, name) || strings.EqualFold(m.UpstreamID, name) {
				return p, m.UpstreamID, nil
			}
		}
	}
	return nil, "", core.Errorf(404, "model_not_found",
		"model %q is not served by any configured provider; try %s", model, r.hint(ctx))
}

func (r *Registry) hint(ctx context.Context) string {
	all, _ := r.AllModels(ctx)
	names := make([]string, 0, len(all))
	for _, m := range all {
		names = append(names, m.ID)
		if len(names) == 5 {
			break
		}
	}
	if len(names) == 0 {
		return "GET /v1/models"
	}
	return strings.Join(names, ", ")
}

// AllModels lists every model across every provider, prefixed and sorted.
// Providers that fail are skipped rather than failing the whole listing, so a
// single expired credential does not blind the client to the rest.
func (r *Registry) AllModels(ctx context.Context) ([]core.Model, error) {
	var out []core.Model
	var errs []string
	for _, p := range r.Providers() {
		models, err := p.Models(ctx)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", p.Name(), err))
			continue
		}
		for _, m := range models {
			if m.Provider == "" {
				m.Provider = p.Name()
			}
			if m.UpstreamID == "" {
				m.UpstreamID = m.ID
			}
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Provider != out[j].Provider {
			return out[i].Provider < out[j].Provider
		}
		return out[i].ID < out[j].ID
	})
	if len(out) == 0 && len(errs) > 0 {
		return nil, core.Errorf(502, "no_models", "no provider could list models (%s)", strings.Join(errs, "; "))
	}
	return out, nil
}

// Authenticator is implemented by providers that can sign the user in
// themselves, rather than relying on a vendor CLI having done it.
type Authenticator interface {
	// AuthDescriptor describes the sign-in flow, or nil if this provider needs
	// no interactive sign-in (an API key, say).
	AuthDescriptor() *oauth.Descriptor
	// SaveToken persists a credential obtained from that flow and makes the
	// running server use it immediately.
	SaveToken(credstore.Token) error
	// Forget removes the credential this server owns. It never touches a
	// vendor CLI's own files.
	Forget() error
	// CredentialSource describes where the credential in use came from, for
	// display. It is empty when there is none.
	CredentialSource() string
}

// AuthStatus is a provider's sign-in state, for the status endpoint and CLI.
type AuthStatus struct {
	Provider    string `json:"provider"`
	DisplayName string `json:"display_name"`
	SignedIn    bool   `json:"signed_in"`
	Source      string `json:"source,omitempty"`
	Plan        string `json:"plan,omitempty"`
	Expires     string `json:"expires,omitempty"`
	CanSignIn   bool   `json:"can_sign_in"`
	Error       string `json:"error,omitempty"`
}
