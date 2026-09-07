// Package codex serves a ChatGPT subscription through the same backend the
// Codex CLI uses, reusing the credentials that CLI already stores.
package codex

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/idrak/subc/internal/core"
	"github.com/idrak/subc/internal/credstore"
)

const (
	defaultBackendURL = "https://chatgpt.com/backend-api/codex/responses"
	// apiBackendURL is used when the credential is a plain API key rather than
	// a subscription token, since that key is not valid against the ChatGPT
	// backend.
	apiBackendURL = "https://api.openai.com/v1/responses"

	// originator identifies the client to the backend. The backend gates the
	// Codex endpoint on a recognised originator.
	originator = "codex_cli_rs"

	// baseInstructions is the harness preamble. It is deliberately short: the
	// caller's own system prompt is appended after it and should dominate.
	baseInstructions = "You are a coding agent running via an OpenAI-compatible API gateway. Respond concisely and directly."
)

// Options configures the adapter.
type Options struct {
	// BackendURL overrides the endpoint. Empty selects the default for the
	// credential type.
	BackendURL string
	// Models overrides the advertised catalogue.
	Models []core.Model
	// Instructions overrides the harness preamble.
	Instructions string
	// AuthPath overrides ~/.codex/auth.json.
	AuthPath string
	// CredentialsPath overrides this server's own credential file.
	CredentialsPath string
	// APIKey supplies a key directly, bypassing the subscription path.
	APIKey string
	// Debug logs raw upstream events to stderr.
	Debug bool
	// HTTPClient allows tests to inject a transport.
	HTTPClient *http.Client
}

type Provider struct {
	opts   Options
	hc     *http.Client
	store  *credstore.Store
	own    credstore.SubcFile
	models []core.Model

	// sessionID is stable for the lifetime of the process, mirroring how the
	// CLI presents one session per invocation.
	sessionID string

	warnOnce sync.Once
}

// New builds the adapter. It does not touch the network or the credential
// file; failures surface from Health and Chat so that one broken provider
// cannot stop the server from starting.
func New(opts Options) *Provider {
	hc := opts.HTTPClient
	if hc == nil {
		hc = &http.Client{
			// No overall timeout: a streaming turn can legitimately run for
			// many minutes. Per-phase limits live on the transport instead.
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

	models := opts.Models
	if len(models) == 0 {
		models = defaultModels
	}
	normalised := make([]core.Model, 0, len(models))
	for _, m := range models {
		m.Provider = "codex"
		if m.UpstreamID == "" {
			m.UpstreamID = m.ID
		}
		normalised = append(normalised, m)
	}

	// Prefer a credential this server obtained itself, then fall back to one
	// the Codex CLI left behind, so both routes work with no configuration.
	own := credstore.SubcFile{Path: opts.CredentialsPath, Key: "codex"}
	chain := &credstore.Chain{Sources: []credstore.Source{
		own,
		credstore.CodexFile{Path: opts.AuthPath},
	}}

	return &Provider{
		opts:      opts,
		hc:        hc,
		store:     credstore.New(chain, newRefresher(hc)),
		own:       own,
		models:    normalised,
		sessionID: newUUID(),
	}
}

func (p *Provider) Name() string { return "codex" }

func (p *Provider) Models(context.Context) ([]core.Model, error) { return p.models, nil }

func (p *Provider) Health(ctx context.Context) error {
	if p.opts.APIKey != "" {
		return nil
	}
	tok, err := p.store.Token(ctx)
	if err != nil {
		return err
	}
	if tok.AccessToken == "" {
		return fmt.Errorf("no usable token in %s", p.store.Describe())
	}
	return nil
}

func (p *Provider) endpoint(tok credstore.Token) string {
	if p.opts.BackendURL != "" {
		return p.opts.BackendURL
	}
	if tok.Plan == "api_key" {
		return apiBackendURL
	}
	return defaultBackendURL
}

// Chat runs one turn. Upstream is always consumed as SSE; a caller that asked
// for a non-streaming response gets it by collecting this stream.
func (p *Provider) Chat(ctx context.Context, req *core.Request) (core.Stream, error) {
	instructions := p.opts.Instructions
	if instructions == "" {
		instructions = baseInstructions
	}

	upstreamModel := req.Model
	body, err := buildRequest(req, upstreamModel, instructions)
	if err != nil {
		return nil, err
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}

	resp, err := p.send(ctx, payload, false)
	if err != nil {
		return nil, err
	}

	streamCtx, cancel := context.WithCancel(ctx)
	stream, emit, finish := core.NewStream(streamCtx, cancel, resp.Body.Close)

	go p.pump(streamCtx, resp, upstreamModel, emit, finish)
	return stream, nil
}

// send performs the HTTP call, refreshing once on a 401 in case the vendor CLI
// rotated the credential underneath us.
func (p *Provider) send(ctx context.Context, payload []byte, retried bool) (*http.Response, error) {
	var tok credstore.Token
	if p.opts.APIKey != "" {
		tok = credstore.Token{AccessToken: p.opts.APIKey, Plan: "api_key"}
	} else {
		var err error
		tok, err = p.store.Token(ctx)
		if err != nil {
			return nil, core.Wrap(err, 401, "credential_unavailable",
				"no ChatGPT credential is available; sign in at /auth or run `subc login codex`")
		}
	}

	url := p.endpoint(tok)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	httpReq.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	httpReq.Header.Set("OpenAI-Beta", "responses=experimental")
	httpReq.Header.Set("originator", originator)
	httpReq.Header.Set("session_id", p.sessionID)
	httpReq.Header.Set("User-Agent", "subc/0.1 (+codex-compatible)")
	if tok.AccountID != "" && tok.Plan != "api_key" {
		httpReq.Header.Set("chatgpt-account-id", tok.AccountID)
	}

	resp, err := p.hc.Do(httpReq)
	if err != nil {
		return nil, core.Wrap(err, 502, "upstream_unreachable", "could not reach "+url)
	}

	if resp.StatusCode == http.StatusUnauthorized && !retried && p.opts.APIKey == "" {
		resp.Body.Close()
		p.store.Invalidate()
		if _, err := p.store.ForceRefresh(ctx); err != nil {
			return nil, core.Wrap(err, 401, "credential_expired",
				"the ChatGPT credential is expired and could not be refreshed; sign in again at /auth or with `subc login codex`")
		}
		return p.send(ctx, payload, true)
	}

	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return nil, upstreamError(resp.StatusCode, raw)
	}
	return resp, nil
}

// upstreamError turns an error body into a typed core error, preserving the
// upstream code where there is one so callers can distinguish a rate limit
// from a bad request.
func upstreamError(status int, raw []byte) *core.Error {
	var parsed struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
			Code    string `json:"code"`
		} `json:"error"`
		Detail string `json:"detail"`
	}
	_ = json.Unmarshal(raw, &parsed)

	msg := parsed.Error.Message
	if msg == "" {
		msg = parsed.Detail
	}
	if msg == "" {
		msg = strings.TrimSpace(string(raw))
	}
	if msg == "" {
		msg = http.StatusText(status)
	}

	code := parsed.Error.Code
	if code == "" {
		switch status {
		case 401, 403:
			code = "authentication_error"
		case 429:
			code = "rate_limit_exceeded"
		default:
			code = "upstream_error"
		}
	}

	return &core.Error{
		Status:    status,
		Code:      code,
		Type:      parsed.Error.Type,
		Message:   msg,
		Provider:  "codex",
		Retryable: status == 429 || status >= 500,
		Upstream:  string(raw),
	}
}

func newUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}
