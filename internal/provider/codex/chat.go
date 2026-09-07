// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/codex/chat.go
// Purpose       : Runs one Codex turn over HTTP, from signed request to stream
// =============================================================================

package codex

import (
	// ===============================
	// standard library
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/core"
	"github.com/idrak/subc/internal/credstore"
)

// =============================================================================
//  Chat - one turn, always streamed off the wire
// =============================================================================

// Chat runs one turn. Upstream is always consumed as SSE; a caller that asked
// for a non-streaming response gets it by collecting this stream.
func (p *Provider) Chat(ctx context.Context, req *core.Request) (core.Stream, error) {
	// ================================================
	// build the payload
	// ================================================

	// ===============================
	// an operator may replace the harness preamble entirely, so only fall back
	// to the built-in text when they have not
	instructions := p.opts.Instructions
	if instructions == "" {
		instructions = baseInstructions
	}

	// ===============================
	// the canonical model id is passed straight through: the catalogue in
	// models.go names models exactly as the backend does
	upstreamModel := req.Model
	body, err := buildRequest(req, upstreamModel, instructions)

	// ===============================
	// a translation failure is the caller's bad request, not an upstream
	// problem, so it is returned before a connection is ever opened
	if err != nil {
		return nil, err
	}

	// ===============================
	// marshalling once here keeps the bytes reusable, which matters because
	// send may replay them after a token refresh
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}

	// ================================================
	// open the upstream stream
	// ================================================

	// ===============================
	// the first attempt is not a retry, so a 401 is still allowed to trigger
	// one refresh inside send
	resp, err := p.send(ctx, payload, false)
	if err != nil {
		return nil, err
	}

	// ===============================
	// the stream owns its own cancellation: a consumer that stops reading must
	// be able to tear down the in-flight HTTP body without touching Chat
	streamCtx, cancel := context.WithCancel(ctx)
	stream, emit, finish := core.NewStream(streamCtx, cancel, resp.Body.Close)

	// ===============================
	// translation runs off the caller's goroutine so Chat can return as soon as
	// the headers are in, which is what makes the first token arrive early
	go p.pump(streamCtx, resp, upstreamModel, emit, finish)
	return stream, nil
}

// =============================================================================
//  send - the signed POST, with one credential refresh built in
// =============================================================================

// send performs the HTTP call, refreshing once on a 401 in case the vendor CLI
// rotated the credential underneath us.
func (p *Provider) send(ctx context.Context, payload []byte, retried bool) (*http.Response, error) {
	// ================================================
	// choose the credential
	// ================================================

	// ===============================
	// an explicitly configured key bypasses the store completely; marking it
	// api_key is what later steers the endpoint away from the ChatGPT host
	var tok credstore.Token
	if p.opts.APIKey != "" {
		tok = credstore.Token{AccessToken: p.opts.APIKey, Plan: "api_key"}
	} else {
		// ===============================
		// nothing on disk means nobody has signed in, which is a user action
		// rather than a fault, so the message names both ways to fix it
		var err error
		tok, err = p.store.Token(ctx)
		if err != nil {
			return nil, core.Wrap(err, 401, "credential_unavailable",
				"no ChatGPT credential is available; sign in at /auth or run `subc login codex`")
		}
	}

	// ================================================
	// build the request
	// ================================================

	// ===============================
	// the host depends on the credential, so it can only be resolved once the
	// token is in hand
	url := p.endpoint(tok)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}

	// ===============================
	// Everything below is guesswork about an undocumented endpoint, copied
	// from the Codex CLI's own traffic. Content-Type and Accept are ordinary
	// HTTP; the rest are the handshake the backend checks.
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")

	// ===============================
	// the subscription session token, presented exactly as a bearer token
	httpReq.Header.Set("Authorization", "Bearer "+tok.AccessToken)

	// ===============================
	// opts the request into the Responses surface; without it the backend
	// answers on the older shape this adapter cannot read
	httpReq.Header.Set("OpenAI-Beta", "responses=experimental")

	// ===============================
	// the backend only serves the Codex path to a client it recognises, and
	// this header is how it recognises one
	httpReq.Header.Set("originator", originator)

	// ===============================
	// one session per process, so the backend groups this server's turns the
	// way it would group a single CLI invocation
	httpReq.Header.Set("session_id", p.sessionID)

	// ===============================
	// honest about who we are: the backend tolerates an unknown agent today,
	// but a spoofed CLI string would be a lie we would have to maintain
	httpReq.Header.Set("User-Agent", "subc/0.1 (+codex-compatible)")

	// ===============================
	// a subscription token is scoped to one ChatGPT account and the backend
	// wants that account echoed back; an API key has no account to echo
	if tok.AccountID != "" && tok.Plan != "api_key" {
		httpReq.Header.Set("chatgpt-account-id", tok.AccountID)
	}

	// ================================================
	// send it
	// ================================================

	// ===============================
	// a transport failure is never the caller's fault, so it surfaces as a
	// gateway error naming the host we could not reach
	resp, err := p.hc.Do(httpReq)
	if err != nil {
		return nil, core.Wrap(err, 502, "upstream_unreachable", "could not reach "+url)
	}

	// ===============================
	// One refresh attempt only, and only for the subscription path: a 401 the
	// first time usually means the CLI rotated the token under us, but a
	// second 401 is a real auth failure that retrying cannot fix.
	if resp.StatusCode == http.StatusUnauthorized && !retried && p.opts.APIKey == "" {
		resp.Body.Close()
		p.store.Invalidate()
		if _, err := p.store.ForceRefresh(ctx); err != nil {
			return nil, core.Wrap(err, 401, "credential_expired",
				"the ChatGPT credential is expired and could not be refreshed; sign in again at /auth or with `subc login codex`")
		}
		return p.send(ctx, payload, true)
	}

	// ===============================
	// the error body is worth more than the status alone, but it is untrusted
	// upstream text, so only a bounded amount of it is read
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return nil, upstreamError(resp.StatusCode, raw)
	}

	// ===============================
	// the body is deliberately left open: the pump owns it from here and is
	// the one that closes it
	return resp, nil
}
