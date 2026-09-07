// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/codex/provider.go
// Purpose       : The Codex subscription adapter type, its options, its wiring
// =============================================================================

// Package codex serves a ChatGPT subscription through the same backend the
// Codex CLI uses, reusing the credentials that CLI already stores.
package codex

import (
	// ===============================
	// standard library
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/core"
	"github.com/idrak/subc/internal/credstore"
)

// =============================================================================
//  backend constants - the undocumented shape of the Codex endpoint
// =============================================================================

// None of this is published by OpenAI. Every value here was read off the Codex
// CLI's own traffic, so treat each one as a guess that the backend may
// invalidate without notice.
const (
	// ===============================
	// the subscription route: a ChatGPT session token is only accepted by the
	// chatgpt.com host, never by the public API host
	defaultBackendURL = "https://chatgpt.com/backend-api/codex/responses"

	// ===============================
	// apiBackendURL is used when the credential is a plain API key rather than
	// a subscription token, since that key is not valid against the ChatGPT
	// backend.
	apiBackendURL = "https://api.openai.com/v1/responses"

	// ===============================
	// originator identifies the client to the backend. The backend gates the
	// Codex endpoint on a recognised originator.
	originator = "codex_cli_rs"

	// ===============================
	// baseInstructions is the harness preamble. It is deliberately short: the
	// caller's own system prompt is appended after it and should dominate.
	baseInstructions = "You are a coding agent running via an OpenAI-compatible API gateway. Respond concisely and directly."
)

// =============================================================================
//  Options - every knob a caller may turn, all of them optional
// =============================================================================

// Options configures the adapter.
type Options struct {
	// ================================================
	// BackendURL overrides the endpoint. Empty selects the default for the
	// credential type.
	BackendURL string

	// ================================================
	// Models overrides the advertised catalogue.
	Models []core.Model

	// ================================================
	// Instructions overrides the harness preamble.
	Instructions string

	// ================================================
	// AuthPath overrides ~/.codex/auth.json.
	AuthPath string

	// ================================================
	// CredentialsPath overrides this server's own credential file.
	CredentialsPath string

	// ================================================
	// APIKey supplies a key directly, bypassing the subscription path.
	APIKey string

	// ================================================
	// Debug logs raw upstream events to stderr.
	Debug bool

	// ================================================
	// HTTPClient allows tests to inject a transport.
	HTTPClient *http.Client
}

// =============================================================================
//  Provider - one adapter instance, shared by every request the server serves
// =============================================================================

type Provider struct {
	// ================================================
	// the caller's configuration, kept verbatim so later reads see exactly what
	// was asked for rather than a normalised copy
	opts Options

	// ================================================
	// the transport used for both chat traffic and token refreshes, so a proxy
	// or a test roundtripper applies to the whole adapter
	hc *http.Client

	// ================================================
	// the credential chain plus its refresher; the store is what decides
	// whether the token on disk is still usable
	store *credstore.Store

	// ================================================
	// the one credential source this server may write to, kept apart from the
	// chain so sign-in and forget never touch the Codex CLI's own file
	own credstore.SubcFile

	// ================================================
	// the catalogue handed to clients, already normalised at construction so
	// the hot path never has to fix it up
	models []core.Model

	// ================================================
	// sessionID is stable for the lifetime of the process, mirroring how the
	// CLI presents one session per invocation.
	sessionID string

	// ================================================
	// reserved for a notice that must be printed at most once per process;
	// nothing arms it today, but a per-turn upstream oddity would otherwise
	// flood the log, which is the case this field exists to cover
	warnOnce sync.Once
}

// =============================================================================
//  New - builds an adapter safe to construct before anyone has logged in
// =============================================================================

// New builds the adapter. It does not touch the network or the credential
// file; failures surface from Health and Chat so that one broken provider
// cannot stop the server from starting.
func New(opts Options) *Provider {
	// ================================================
	// transport
	// ================================================

	// ===============================
	// a caller-supplied client wins outright: that is how tests point the
	// adapter at a fake backend
	hc := opts.HTTPClient

	// ===============================
	// no overall timeout: a streaming turn can legitimately run for many
	// minutes, so the limits below bound each phase instead of the whole call
	if hc == nil {
		hc = &http.Client{
			Transport: &http.Transport{
				Proxy:                 http.ProxyFromEnvironment,
				MaxIdleConnsPerHost:   8,
				IdleConnTimeout:       90 * time.Second,
				TLSHandshakeTimeout:   15 * time.Second,
				ResponseHeaderTimeout: 120 * time.Second,
				ExpectContinueTimeout: 1 * time.Second,
				ForceAttemptHTTP2:     true,
			},
		}
	}

	// ================================================
	// catalogue
	// ================================================

	// ===============================
	// config may replace the built-in list outright, which is the escape hatch
	// for a model OpenAI ships after this binary was built
	models := opts.Models
	if len(models) == 0 {
		models = defaultModels
	}

	// ===============================
	// stamping the provider name and defaulting the upstream id here means the
	// request path can send m.UpstreamID without ever checking it
	normalised := make([]core.Model, 0, len(models))
	for _, m := range models {
		m.Provider = "codex"
		if m.UpstreamID == "" {
			m.UpstreamID = m.ID
		}
		normalised = append(normalised, m)
	}

	// ================================================
	// credentials
	// ================================================

	// ===============================
	// Prefer a credential this server obtained itself, then fall back to one
	// the Codex CLI left behind, so both routes work with no configuration.
	own := credstore.SubcFile{Path: opts.CredentialsPath, Key: "codex"}
	chain := &credstore.Chain{Sources: []credstore.Source{
		own,
		credstore.CodexFile{Path: opts.AuthPath},
	}}

	// ===============================
	// the session id is minted once and reused for every turn, because the
	// backend treats it as the identity of a single CLI invocation
	return &Provider{
		opts:      opts,
		hc:        hc,
		store:     credstore.New(chain, newRefresher(hc)),
		own:       own,
		models:    normalised,
		sessionID: newUUID(),
	}
}

// =============================================================================
//  Name - the key this adapter is registered and addressed under
// =============================================================================

func (p *Provider) Name() string { return "codex" }

// =============================================================================
//  Models - the advertised catalogue, fixed for the life of the process
// =============================================================================

// The backend has no listing endpoint for subscription credentials, so
// there is nothing to query and no reason for this to fail.
func (p *Provider) Models(context.Context) ([]core.Model, error) { return p.models, nil }

// =============================================================================
//  Health - can this adapter serve a turn right now?
// =============================================================================

func (p *Provider) Health(ctx context.Context) error {
	// ===============================
	// an explicit key needs no store and cannot expire on us, so there is
	// nothing left to check
	if p.opts.APIKey != "" {
		return nil
	}

	// ===============================
	// reading through the store refreshes a stale token, so a healthy answer
	// here means the next turn will not have to
	tok, err := p.store.Token(ctx)
	if err != nil {
		return err
	}

	// ===============================
	// a source can exist and still yield nothing usable; naming the source
	// tells the operator which file to go and fix
	if tok.AccessToken == "" {
		return fmt.Errorf("no usable token in %s", p.store.Describe())
	}
	return nil
}

// =============================================================================
//  endpoint - picks the host that will actually accept this credential
// =============================================================================

func (p *Provider) endpoint(tok credstore.Token) string {
	// ===============================
	// an operator override is absolute: it is the only way to aim the adapter
	// at a proxy or a replacement path when the backend moves
	if p.opts.BackendURL != "" {
		return p.opts.BackendURL
	}

	// ===============================
	// an API key is rejected by the ChatGPT host, so a key-shaped credential
	// has to go to the public API instead
	if tok.Plan == "api_key" {
		return apiBackendURL
	}

	// ===============================
	// the subscription route, which is the whole point of this adapter
	return defaultBackendURL
}
