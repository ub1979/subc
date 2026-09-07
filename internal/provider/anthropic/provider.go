// Package anthropic serves a Claude subscription through the Messages API,
// reusing the OAuth credential that Claude Code already stores on this machine.
package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/idrak/subc/internal/core"
	"github.com/idrak/subc/internal/credstore"
)

const (
	defaultBaseURL   = "https://api.anthropic.com"
	oauthTokenURL    = "https://console.anthropic.com/v1/oauth/token"
	oauthClientID    = "9d1c250a-e61b-44d9-88ed-5944d1962f5e"
	apiVersion       = "2023-06-01"
	oauthBeta        = "oauth-2025-04-20"
	defaultMaxTokens = 8192
)

type Options struct {
	BaseURL  string
	Models   []core.Model
	CredPath string
	// CredentialsPath overrides this server's own credential file.
	CredentialsPath string
	APIKey          string // an explicit key bypasses the OAuth path entirely
	Debug           bool
	HTTPClient      *http.Client
}

type Provider struct {
	opts   Options
	hc     *http.Client
	store  *credstore.Store
	own    credstore.SubcFile
	models []core.Model
}

func New(opts Options) *Provider {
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

	models := opts.Models
	if len(models) == 0 {
		models = defaultModels
	}
	normalised := make([]core.Model, 0, len(models))
	for _, m := range models {
		m.Provider = "claude"
		if m.UpstreamID == "" {
			m.UpstreamID = m.ID
		}
		normalised = append(normalised, m)
	}

	// Prefer a credential this server obtained itself; otherwise fall back to
	// Claude Code's own, which lives in the macOS Keychain when it can and in
	// a dotfile otherwise.
	own := credstore.SubcFile{Path: opts.CredentialsPath, Key: "claude"}
	chain := &credstore.Chain{Sources: []credstore.Source{
		own,
		credstore.AnthropicKeychain{},
		credstore.AnthropicFile{Path: opts.CredPath},
	}}

	return &Provider{
		opts:   opts,
		hc:     hc,
		store:  credstore.New(chain, newRefresher(hc)),
		own:    own,
		models: normalised,
	}
}

func (p *Provider) Name() string { return "claude" }

func (p *Provider) Models(context.Context) ([]core.Model, error) { return p.models, nil }

func (p *Provider) Health(ctx context.Context) error {
	if p.opts.APIKey != "" {
		return nil
	}
	_, err := p.store.Token(ctx)
	return err
}

func (p *Provider) baseURL() string {
	if p.opts.BaseURL != "" {
		return strings.TrimRight(p.opts.BaseURL, "/")
	}
	return defaultBaseURL
}

func (p *Provider) Chat(ctx context.Context, req *core.Request) (core.Stream, error) {
	usingOAuth := p.opts.APIKey == ""

	body, err := buildRequest(req, req.Model, usingOAuth, defaultMaxTokens)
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
	go p.pump(streamCtx, resp, req.Model, emit, finish)
	return stream, nil
}

func (p *Provider) send(ctx context.Context, payload []byte, retried bool) (*http.Response, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL()+"/v1/messages", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	httpReq.Header.Set("anthropic-version", apiVersion)
	httpReq.Header.Set("User-Agent", "subc/0.1")

	if p.opts.APIKey != "" {
		httpReq.Header.Set("x-api-key", p.opts.APIKey)
	} else {
		tok, err := p.store.Token(ctx)
		if err != nil {
			return nil, core.Wrap(err, 401, "credential_unavailable",
				"no Claude credential is available; sign in at /auth or run `subc login claude`")
		}
		httpReq.Header.Set("Authorization", "Bearer "+tok.AccessToken)
		httpReq.Header.Set("anthropic-beta", oauthBeta)
	}

	resp, err := p.hc.Do(httpReq)
	if err != nil {
		return nil, core.Wrap(err, 502, "upstream_unreachable", "could not reach "+p.baseURL())
	}

	if resp.StatusCode == http.StatusUnauthorized && !retried && p.opts.APIKey == "" {
		resp.Body.Close()
		p.store.Invalidate()
		if _, err := p.store.ForceRefresh(ctx); err != nil {
			return nil, core.Wrap(err, 401, "credential_expired",
				"the Claude credential is expired and could not be refreshed; sign in again at /auth or with `subc login claude`")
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

func upstreamError(status int, raw []byte) *core.Error {
	var parsed struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &parsed)

	msg := parsed.Error.Message
	if msg == "" {
		msg = strings.TrimSpace(string(raw))
	}
	if msg == "" {
		msg = http.StatusText(status)
	}
	code := parsed.Error.Type
	if code == "" {
		code = fmt.Sprintf("http_%d", status)
	}
	return &core.Error{
		Status:    status,
		Code:      code,
		Type:      parsed.Error.Type,
		Message:   msg,
		Provider:  "claude",
		Retryable: status == 429 || status >= 500,
		Upstream:  string(raw),
	}
}

// newRefresher exchanges the Claude Code refresh token for a new access token.
func newRefresher(hc *http.Client) credstore.Refresher {
	return func(ctx context.Context, refreshToken string) (credstore.Token, error) {
		body, _ := json.Marshal(map[string]string{
			"grant_type":    "refresh_token",
			"refresh_token": refreshToken,
			"client_id":     oauthClientID,
		})
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, oauthTokenURL, bytes.NewReader(body))
		if err != nil {
			return credstore.Token{}, err
		}
		req.Header.Set("Content-Type", "application/json")

		resp, err := hc.Do(req)
		if err != nil {
			return credstore.Token{}, err
		}
		defer resp.Body.Close()

		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		var out struct {
			AccessToken  string `json:"access_token"`
			RefreshToken string `json:"refresh_token"`
			ExpiresIn    int    `json:"expires_in"`
			Scope        string `json:"scope"`
			Error        string `json:"error"`
			ErrorDesc    string `json:"error_description"`
		}
		_ = json.Unmarshal(raw, &out)

		if resp.StatusCode != http.StatusOK || out.AccessToken == "" {
			msg := out.ErrorDesc
			if msg == "" {
				msg = out.Error
			}
			if msg == "" {
				msg = strings.TrimSpace(string(raw))
			}
			return credstore.Token{}, fmt.Errorf("oauth refresh failed (%d): %s", resp.StatusCode, msg)
		}

		tok := credstore.Token{AccessToken: out.AccessToken, RefreshToken: out.RefreshToken}
		if out.ExpiresIn > 0 {
			tok.Expires = time.Now().Add(time.Duration(out.ExpiresIn) * time.Second)
		}
		if out.Scope != "" {
			tok.Scopes = strings.Fields(out.Scope)
		}
		return tok, nil
	}
}
