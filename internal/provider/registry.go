// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/registry.go
// Purpose       : Routes a caller-facing model name to the provider serving it
// =============================================================================

package provider

import (
	// ===============================
	// standard library
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	// ===============================
	// own packages
	"github.com/idrak/subc/internal/core"
)

// =============================================================================
//  Registry - the routing table from model name to the provider that serves it
// =============================================================================

// Registry resolves model names to providers.
type Registry struct {
	// ================================================
	// providers are registered at start-up but read on every request, so the
	// lock is held for reads far more often than for writes
	mu sync.RWMutex

	// ================================================
	// registration order is the order the user configured, and it decides
	// which provider wins a bare model name that two of them advertise
	order  []string
	byName map[string]Provider

	// ================================================
	// an alias is the user's own short name for a route

	// aliases maps a caller-facing model name to "provider/upstreamModel".
	aliases map[string]string
}

// =============================================================================
//  NewRegistry - an empty registry ready to be filled at start-up
// =============================================================================

func NewRegistry() *Registry {
	// ===============================
	// both maps are written before any request arrives, so they are made here
	// rather than lazily on first use
	return &Registry{byName: map[string]Provider{}, aliases: map[string]string{}}
}

// =============================================================================
//  Register - adds a provider, or replaces one already under its name
// =============================================================================

func (r *Registry) Register(p Provider) {
	// ===============================
	// registration mutates both the order and the lookup, so it takes the
	// write lock for the whole call
	r.mu.Lock()
	defer r.mu.Unlock()

	// ===============================
	// re-registering the same name replaces the provider without moving it in
	// the order, so a reload does not reshuffle bare-name precedence
	if _, dup := r.byName[p.Name()]; !dup {
		r.order = append(r.order, p.Name())
	}
	r.byName[p.Name()] = p
}

// =============================================================================
//  Alias - gives a route a second, caller-chosen name
// =============================================================================

// Alias maps a caller-facing name onto a target of the form "provider/model".
func (r *Registry) Alias(from, to string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	// ===============================
	// aliases are matched case-insensitively, so the key is folded once here
	// rather than on every lookup
	r.aliases[strings.ToLower(from)] = to
}

// =============================================================================
//  Get - looks a provider up by its routing prefix
// =============================================================================

func (r *Registry) Get(name string) (Provider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	// ===============================
	// the caller decides what a miss means, so this reports absence rather
	// than inventing an error
	p, ok := r.byName[name]
	return p, ok
}

// =============================================================================
//  Providers - every registered provider, in the order they were configured
// =============================================================================

// Providers returns the registered providers in registration order.
func (r *Registry) Providers() []Provider {
	r.mu.RLock()
	defer r.mu.RUnlock()

	// ===============================
	// a copy is returned so a caller can iterate without holding the lock,
	// which matters because iteration calls out to each provider
	out := make([]Provider, 0, len(r.order))
	for _, n := range r.order {
		out = append(out, r.byName[n])
	}
	return out
}

// =============================================================================
//  Resolve - turns whatever the client asked for into a provider and a model
// =============================================================================

// Resolve maps a caller-facing model name to a provider and the upstream model
// name to send it. Accepted forms, in order of precedence:
//
//	"codex/gpt-5"   explicit provider prefix
//	"my-alias"      a configured alias
//	"gpt-5"         a bare name, matched against every provider's model list
func (r *Registry) Resolve(ctx context.Context, model string) (Provider, string, error) {
	// ===============================
	// an empty model is the client's mistake, not a routing failure, so it is
	// refused before any lookup work
	name := strings.TrimSpace(model)
	if name == "" {
		return nil, "", core.Errorf(400, "missing_model", "no model specified")
	}

	// ===============================
	// only ":latest" is dropped; any other tag is left alone because it may be
	// part of a real upstream model name

	// Ollama clients habitually append a tag, e.g. "gpt-5:latest".
	if i := strings.LastIndex(name, ":"); i > 0 {
		if tag := name[i+1:]; tag == "latest" {
			name = name[:i]
		}
	}

	// ===============================
	// the alias is expanded first so the rest of this function only ever sees
	// the two canonical forms, prefixed or bare
	r.mu.RLock()
	if target, ok := r.aliases[strings.ToLower(name)]; ok {
		name = target
	}
	r.mu.RUnlock()

	// ===============================
	// an explicit prefix is the user being specific, so it is honoured without
	// consulting any catalogue, and a bad prefix is reported as such
	if pname, upstream, ok := strings.Cut(name, "/"); ok {
		p, found := r.Get(pname)
		if !found {
			return nil, "", core.Errorf(404, "unknown_provider", "no provider named %q", pname)
		}
		return p, upstream, nil
	}

	// ===============================
	// a bare name is matched against the catalogues in registration order, so
	// the first configured provider wins a name two of them advertise
	for _, p := range r.Providers() {
		// ===============================
		// a provider whose credential has expired cannot list, and must not
		// stop a healthy provider further down from answering
		models, err := p.Models(ctx)
		if err != nil {
			continue
		}
		// ===============================
		// either the caller-facing id or the upstream id is accepted, so a
		// client may use whichever name it already knows
		for _, m := range models {
			if strings.EqualFold(m.ID, name) || strings.EqualFold(m.UpstreamID, name) {
				return p, m.UpstreamID, nil
			}
		}
	}

	// ===============================
	// the error carries real model names, because the usual cause is a typo or
	// a provider that is not signed in
	return nil, "", core.Errorf(404, "model_not_found",
		"model %q is not served by any configured provider; try %s", model, r.hint(ctx))
}

// =============================================================================
//  AllModels - the catalogue of every provider, prefixed and sorted
// =============================================================================

// AllModels lists every model across every provider, prefixed and sorted.
// Providers that fail are skipped rather than failing the whole listing, so a
// single expired credential does not blind the client to the rest.
func (r *Registry) AllModels(ctx context.Context) ([]core.Model, error) {
	var out []core.Model
	var errs []string

	// ===============================
	// each provider is asked in turn, and its failure is recorded rather than
	// returned, so one dead credential does not empty the listing
	for _, p := range r.Providers() {
		models, err := p.Models(ctx)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", p.Name(), err))
			continue
		}
		// ===============================
		// a provider may leave these blank because it knows its own identity;
		// the registry is the only place that can fill them in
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

	// ===============================
	// grouping by provider then by id gives the client a stable listing that
	// does not reorder between calls
	sort.Slice(out, func(i, j int) bool {
		if out[i].Provider != out[j].Provider {
			return out[i].Provider < out[j].Provider
		}
		return out[i].ID < out[j].ID
	})

	// ===============================
	// nothing at all from anyone is an upstream problem worth reporting; an
	// empty catalogue with no errors is simply a server with no providers
	if len(out) == 0 && len(errs) > 0 {
		return nil, core.Errorf(502, "no_models", "no provider could list models (%s)", strings.Join(errs, "; "))
	}
	return out, nil
}

// =============================================================================
//  hint - a few real model names to put in a "model not found" message
// =============================================================================

func (r *Registry) hint(ctx context.Context) string {
	// ===============================
	// this runs on an error path, so a listing failure is swallowed rather
	// than replacing the routing error the caller actually needs
	all, _ := r.AllModels(ctx)

	// ===============================
	// five names is enough to show the shape of what is available without
	// turning an error message into a catalogue
	names := make([]string, 0, len(all))
	for _, m := range all {
		names = append(names, m.ID)
		if len(names) == 5 {
			break
		}
	}

	// ===============================
	// with nothing to suggest, point at the endpoint that would have listed
	// them, since the real problem is upstream rather than the model name
	if len(names) == 0 {
		return "GET /v1/models"
	}
	return strings.Join(names, ", ")
}
