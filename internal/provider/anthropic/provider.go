// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/anthropic/provider.go
// Purpose       : Construction and identity of the Claude subscription provider
// =============================================================================

// Package anthropic serves a Claude subscription through the Messages API,
// reusing the OAuth credential that Claude Code already stores on this machine.
package anthropic

import (
	// ===============================
	// standard library
	"context"
	"net/http"
	"strings"
	"time"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/core"
	"github.com/idrak/subc/internal/credstore"
)

// =============================================================================
//  upstream constants - fixed by Anthropic, not by this server's configuration
// =============================================================================

const (
	// ===============================
	// where the Messages API lives when the operator has not pointed us at a
	// proxy or a test double
	defaultBaseURL = "https://api.anthropic.com"

	// ===============================
	// the refresh grant is served by the console host, not by the API host
	oauthTokenURL = "https://console.anthropic.com/v1/oauth/token"

	// ===============================
	// Anthropic's public client registration for Claude Code; a subscription
	// token is only ever issued to this client id
	oauthClientID = "9d1c250a-e61b-44d9-88ed-5944d1962f5e"

	// ===============================
	// pins the wire format the request builder writes and the pump reads
	apiVersion = "2023-06-01"

	// ===============================
	// the beta flag that lets a subscription OAuth token stand in for an API key
	oauthBeta = "oauth-2025-04-20"

	// ===============================
	// callers are allowed to omit a limit, but the API insists on one
	defaultMaxTokens = 8192
)

// =============================================================================
//  Options - everything an operator can vary about this provider
// =============================================================================

type Options struct {
	// ================================================
	// points the adapter at a proxy or a test double instead of the real API
	BaseURL string

	// ================================================
	// overrides the built-in catalogue when the operator declares models in
	// config
	Models []core.Model

	// ================================================
	// where Claude Code's own dotfile credential is looked for
	CredPath string

	// ================================================
	// the slot this server writes to after its own sign-in, kept separate from
	// Claude Code's file so the two never overwrite each other

	// CredentialsPath overrides this server's own credential file.
	CredentialsPath string

	// ================================================
	// an explicit key bypasses the OAuth path entirely
	APIKey string

	// ================================================
	// turns on logging of events the pump could not parse
	Debug bool

	// ================================================
	// lets a caller supply a pre-configured client, chiefly for tests
	HTTPClient *http.Client
}

// =============================================================================
//  Provider - one configured Claude adapter, safe to share across requests
// =============================================================================

type Provider struct {
	// ================================================
	// the options this provider was built from, consulted on every request
	opts Options

	// ================================================
	// a single client so connections are pooled across streams
	hc *http.Client

	// ================================================
	// resolves and refreshes whichever credential is available
	store *credstore.Store

	// ================================================
	// this server's own credential slot, the only one it may write to
	own credstore.SubcFile

	// ================================================
	// the catalogue already normalised, so Models can hand it back as is
	models []core.Model
}

// =============================================================================
//  New - builds a Provider from Options, filling in every default it needs
// =============================================================================

func New(opts Options) *Provider {
	// ================================================
	// transport
	// ================================================

	// ===============================
	// only build a client when the caller did not supply one; the timeouts are
	// generous because a streamed completion holds the response open for a long
	// time and a short deadline would cut answers off mid-sentence
	hc := opts.HTTPClient
	if hc == nil {
		hc = &http.Client{Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			MaxIdleConnsPerHost:   8,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   15 * time.Second,
			ResponseHeaderTimeout: 120 * time.Second,
			ForceAttemptHTTP2:     true,
		}}
	}

	// ================================================
	// catalogue
	// ================================================

	// ===============================
	// an operator who declared no models gets the built-in list
	models := opts.Models
	if len(models) == 0 {
		models = defaultModels
	}

	// ===============================
	// every advertised model has to name this provider, and a model that does
	// not declare a separate upstream id is sent under its own id
	normalised := make([]core.Model, 0, len(models))
	for _, m := range models {
		m.Provider = "claude"
		if m.UpstreamID == "" {
			m.UpstreamID = m.ID
		}
		normalised = append(normalised, m)
	}

	// ================================================
	// credentials
	// ================================================

	// Prefer a credential this server obtained itself; otherwise fall back to
	// Claude Code's own, which lives in the macOS Keychain when it can and in
	// a dotfile otherwise.
	own := credstore.SubcFile{Path: opts.CredentialsPath, Key: "claude"}
	chain := &credstore.Chain{Sources: []credstore.Source{
		own,
		credstore.AnthropicKeychain{},
		credstore.AnthropicFile{Path: opts.CredPath},
	}}

	// ===============================
	// the store owns both lookup and refresh, so the request path never has to
	// think about which source the token came from
	return &Provider{
		opts:   opts,
		hc:     hc,
		store:  credstore.New(chain, newRefresher(hc)),
		own:    own,
		models: normalised,
	}
}

// =============================================================================
//  Name - the identifier this provider is addressed by in routes and config
// =============================================================================

func (p *Provider) Name() string { return "claude" }

// =============================================================================
//  Models - the advertised catalogue, already normalised at construction
// =============================================================================

func (p *Provider) Models(context.Context) ([]core.Model, error) { return p.models, nil }

// =============================================================================
//  Health - reports whether this provider could serve a request right now
// =============================================================================

func (p *Provider) Health(ctx context.Context) error {
	// ===============================
	// an explicit API key needs no resolution, so there is nothing that can be
	// unhealthy about it
	if p.opts.APIKey != "" {
		return nil
	}

	// ===============================
	// health is exactly the question of whether a usable token can be produced,
	// which is what resolving one answers
	_, err := p.store.Token(ctx)
	return err
}

// =============================================================================
//  baseURL - the host every request is sent to
// =============================================================================

func (p *Provider) baseURL() string {
	// ===============================
	// the trailing slash is trimmed because callers append a rooted path and
	// two slashes would not route
	if p.opts.BaseURL != "" {
		return strings.TrimRight(p.opts.BaseURL, "/")
	}

	// ===============================
	// nothing configured means the real service
	return defaultBaseURL
}
