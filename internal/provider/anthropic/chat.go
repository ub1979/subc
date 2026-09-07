// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/anthropic/chat.go
// Purpose       : Issuing one authenticated Messages API call and streaming it
// =============================================================================

package anthropic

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
)

// =============================================================================
//  Chat - turns one canonical request into a live stream of canonical events
// =============================================================================

func (p *Provider) Chat(ctx context.Context, req *core.Request) (core.Stream, error) {
	// ===============================
	// the absence of an explicit key is what puts us on the subscription path,
	// which the request body has to be shaped for
	usingOAuth := p.opts.APIKey == ""

	// ================================================
	// wire body
	// ================================================

	// ===============================
	// the canonical request is rejected here rather than upstream when it
	// cannot be expressed in this API at all
	body, err := buildRequest(req, req.Model, usingOAuth, defaultMaxTokens)
	if err != nil {
		return nil, err
	}

	// ===============================
	// encoding failure would mean a body we built ourselves is not valid JSON,
	// so it is reported rather than sent
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}

	// ================================================
	// upstream call
	// ================================================

	// ===============================
	// first attempt; send retries once on its own if the credential turns out
	// to be stale
	resp, err := p.send(ctx, payload, false)
	if err != nil {
		return nil, err
	}

	// ================================================
	// hand the stream over
	// ================================================

	// ===============================
	// the stream outlives this call, so it gets its own cancellable context;
	// cancelling it is what closes the upstream body and stops the pump
	streamCtx, cancel := context.WithCancel(ctx)
	stream, emit, finish := core.NewStream(streamCtx, cancel, resp.Body.Close)

	// ===============================
	// the pump runs in the background so Chat can return as soon as the
	// upstream headers are in, well before the first token arrives
	go p.pump(streamCtx, resp, req.Model, emit, finish)
	return stream, nil
}

// =============================================================================
//  send - posts the payload with whichever credential applies, once retrying
// =============================================================================

func (p *Provider) send(ctx context.Context, payload []byte, retried bool) (*http.Response, error) {
	// ================================================
	// build the request
	// ================================================

	// ===============================
	// a malformed base URL is a configuration fault, so it surfaces before any
	// credential work is done
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL()+"/v1/messages", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}

	// ===============================
	// the stream is served as server-sent events, and the version header is
	// what pins the response schema the pump was written against
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	httpReq.Header.Set("anthropic-version", apiVersion)
	httpReq.Header.Set("User-Agent", "subc/0.1")

	// ================================================
	// authenticate
	// ================================================

	if p.opts.APIKey != "" {
		// ===============================
		// an explicit key is billed directly and needs none of the
		// subscription machinery
		httpReq.Header.Set("x-api-key", p.opts.APIKey)
	} else {
		// ===============================
		// no credential at all is a user-fixable state, so it is reported as
		// an actionable 401 rather than as a transport failure
		tok, err := p.store.Token(ctx)
		if err != nil {
			return nil, core.Wrap(err, 401, "credential_unavailable",
				"no Claude credential is available; sign in at /auth or run `subc login claude`")
		}

		// ===============================
		// a subscription token is only accepted as a bearer credential
		// alongside the beta flag that opts into that mode
		httpReq.Header.Set("Authorization", "Bearer "+tok.AccessToken)
		httpReq.Header.Set("anthropic-beta", oauthBeta)
	}

	// ================================================
	// perform
	// ================================================

	// ===============================
	// a transport error is the operator's network or DNS, not the caller's
	// request, so it is reported as a gateway failure naming the host
	resp, err := p.hc.Do(httpReq)
	if err != nil {
		return nil, core.Wrap(err, 502, "upstream_unreachable", "could not reach "+p.baseURL())
	}

	// ================================================
	// recover from a stale token
	// ================================================

	// ===============================
	// one refresh attempt only; a second 401 is a real auth failure rather
	// than a token that merely expired between resolution and use, and the
	// API-key path has nothing to refresh
	if resp.StatusCode == http.StatusUnauthorized && !retried && p.opts.APIKey == "" {
		// ===============================
		// the body is drained-and-closed before retrying so the connection can
		// go back to the pool
		resp.Body.Close()

		// ===============================
		// drop the cached token first, so the forced refresh cannot be served
		// from the very value that was just rejected
		p.store.Invalidate()
		if _, err := p.store.ForceRefresh(ctx); err != nil {
			return nil, core.Wrap(err, 401, "credential_expired",
				"the Claude credential is expired and could not be refreshed; sign in again at /auth or with `subc login claude`")
		}

		// ===============================
		// same payload, fresh credential, and marked as the last attempt
		return p.send(ctx, payload, true)
	}

	// ================================================
	// upstream refusals
	// ================================================

	// ===============================
	// the body is read for its message but capped, because an error page from
	// a proxy in the middle can be arbitrarily large
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return nil, upstreamError(resp.StatusCode, raw)
	}

	// ===============================
	// the body is deliberately left open; the pump owns it from here
	return resp, nil
}
