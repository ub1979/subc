// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/server/server_test.go
// Purpose       : End-to-end tests of the assembled server over its three APIs
// =============================================================================

package server_test

import (
	// ===============================
	// standard library
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	// ===============================
	// own packages
	"github.com/idrak/subc/internal/config"
	"github.com/idrak/subc/internal/server"
)

// =============================================================================
//  newTestServer - a real server, built the way a real run builds one
// =============================================================================

func newTestServer(t *testing.T, cfg *config.Config) *httptest.Server {
	t.Helper()
	// ===============================
	// the log is discarded: these tests judge responses, and start-up chatter
	// would drown the failures that matter
	logger := log.New(io.Discard, "", 0)
	// ===============================
	// going through Build and Router rather than a hand-made handler is the
	// point — the wiring is what is under test
	reg, err := server.Build(cfg, logger)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	srv := httptest.NewServer(server.Router(cfg, reg, logger))
	t.Cleanup(srv.Close)
	return srv
}

// =============================================================================
//  mockConfig - the smallest config that serves something answerable
// =============================================================================

func mockConfig() *config.Config {
	// ===============================
	// port 0 lets the test bind without colliding with a real subc, and the
	// alias exercises the name a client sends against the name we serve
	return &config.Config{
		Listen:    "127.0.0.1:0",
		Providers: []config.Provider{{Type: "mock"}},
		Aliases:   map[string]string{"gpt-4o": "mock/echo"},
	}
}

// =============================================================================
//  post - sends one JSON request to the test server
// =============================================================================

func post(t *testing.T, srv *httptest.Server, path, body string, headers map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	// ===============================
	// every surface here takes JSON; the extra headers are how a test adds a
	// key or an API version
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	// ===============================
	// closing on cleanup keeps each test body free of defer noise
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

// =============================================================================
//  readAll - drains a body, since a streamed answer is judged as a whole
// =============================================================================

func readAll(t *testing.T, r io.Reader) string {
	t.Helper()
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// =============================================================================
//  TestOpenAIChatCompletionsResolvesAlias - an alias must not leak upstream
// =============================================================================

// An alias must resolve, and the response must echo the name the client sent
// rather than the upstream one, since clients match on what they asked for.
func TestOpenAIChatCompletionsResolvesAlias(t *testing.T) {
	srv := newTestServer(t, mockConfig())
	resp := post(t, srv, "/v1/chat/completions",
		`{"model":"gpt-4o","messages":[{"role":"user","content":"hello"}]}`, nil)

	// ===============================
	// the body is quoted on failure, because a 4xx here carries the reason
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, readAll(t, resp.Body))
	}
	// ===============================
	// only the three fields a client actually reads are decoded
	var out struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	// ===============================
	// the alias was resolved for routing, but the client-facing name is what
	// comes back
	if out.Model != "gpt-4o" {
		t.Errorf("model = %q, want the client-facing name", out.Model)
	}
	// ===============================
	// the mock echoes, so the prompt proves the turn reached the provider
	if out.Choices[0].Message.Content != "You said: hello" {
		t.Errorf("content = %q", out.Choices[0].Message.Content)
	}
	// ===============================
	// a missing finish_reason makes some clients wait forever for more
	if out.Choices[0].FinishReason != "stop" {
		t.Errorf("finish_reason = %q", out.Choices[0].FinishReason)
	}
}

// =============================================================================
//  TestOpenAIAcceptsArrayContent - both content spellings must work
// =============================================================================

// The array form of content must be accepted, not just the string form.
func TestOpenAIAcceptsArrayContent(t *testing.T) {
	srv := newTestServer(t, mockConfig())
	resp := post(t, srv, "/v1/chat/completions",
		`{"model":"echo","messages":[{"role":"user","content":[{"type":"text","text":"parts"}]}]}`, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, readAll(t, resp.Body))
	}
	// ===============================
	// the echoed text proves the parts were flattened rather than dropped
	if !strings.Contains(readAll(t, resp.Body), "You said: parts") {
		t.Error("array-form content was not passed through")
	}
}

// =============================================================================
//  TestOpenAIStreamTerminatesWithDone - an SSE turn must end as clients expect
// =============================================================================

func TestOpenAIStreamTerminatesWithDone(t *testing.T) {
	srv := newTestServer(t, mockConfig())
	resp := post(t, srv, "/v1/chat/completions",
		`{"model":"echo","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"hi"}]}`, nil)

	body := readAll(t, resp.Body)
	// ===============================
	// clients switch to their SSE parser on this content type alone
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Errorf("content-type = %q", ct)
	}
	// ===============================
	// without the sentinel a client keeps the connection open waiting for more
	if !strings.HasSuffix(strings.TrimSpace(body), "data: [DONE]") {
		t.Errorf("stream did not end with [DONE]:\n%s", body)
	}
	// ===============================
	// the role is announced once, in the first chunk, as the format requires
	if !strings.Contains(body, `"role":"assistant"`) {
		t.Error("first chunk did not announce the assistant role")
	}
	// ===============================
	// the terminal chunk is how a client learns the turn ended normally
	if !strings.Contains(body, `"finish_reason":"stop"`) {
		t.Error("no terminal chunk carried a finish_reason")
	}
	// ===============================
	// usage was asked for explicitly, so its absence is a broken promise
	if !strings.Contains(body, `"usage"`) {
		t.Error("include_usage was requested but no usage chunk was sent")
	}
}

// =============================================================================
//  TestAnthropicMessagesStream - the Messages event sequence must be complete
// =============================================================================

func TestAnthropicMessagesStream(t *testing.T) {
	srv := newTestServer(t, mockConfig())
	resp := post(t, srv, "/v1/messages",
		`{"model":"echo","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"ping"}]}`,
		map[string]string{"anthropic-version": "2023-06-01"})

	body := readAll(t, resp.Body)
	// ===============================
	// an Anthropic client is a state machine over these events, and a missing
	// one leaves it stuck rather than merely under-informed
	for _, want := range []string{
		"event: message_start", "event: content_block_start",
		"event: content_block_delta", "event: content_block_stop",
		"event: message_delta", "event: message_stop",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in:\n%s", want, body)
		}
	}
}

// =============================================================================
//  TestAnthropicRequiresMaxTokens - a missing max_tokens must be named
// =============================================================================

// max_tokens is mandatory in the Messages API; omitting it is a client bug we
// should name rather than silently defaulting.
func TestAnthropicRequiresMaxTokens(t *testing.T) {
	srv := newTestServer(t, mockConfig())
	resp := post(t, srv, "/v1/messages",
		`{"model":"echo","messages":[{"role":"user","content":"ping"}]}`, nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
	// ===============================
	// naming the field is what makes the error actionable for the client author
	if !strings.Contains(readAll(t, resp.Body), "max_tokens") {
		t.Error("error did not mention max_tokens")
	}
}

// =============================================================================
//  TestOllamaChatStreamsNDJSON - the Ollama surface must frame as Ollama does
// =============================================================================

// Ollama streams NDJSON, not SSE. Every line must be a standalone JSON object
// and the last one must carry done:true.
func TestOllamaChatStreamsNDJSON(t *testing.T) {
	srv := newTestServer(t, mockConfig())
	resp := post(t, srv, "/api/chat",
		`{"model":"mock/echo:latest","messages":[{"role":"user","content":"yo"}]}`, nil)

	// ===============================
	// Ollama clients key off this exact content type
	if ct := resp.Header.Get("Content-Type"); ct != "application/x-ndjson" {
		t.Errorf("content-type = %q", ct)
	}
	// ===============================
	// one frame would mean the answer was buffered rather than streamed
	lines := strings.Split(strings.TrimSpace(readAll(t, resp.Body)), "\n")
	if len(lines) < 2 {
		t.Fatalf("expected several frames, got %d", len(lines))
	}
	for i, line := range lines {
		// ===============================
		// every line stands alone, since a client parses them one at a time
		var frame map[string]any
		if err := json.Unmarshal([]byte(line), &frame); err != nil {
			t.Fatalf("frame %d is not JSON: %v", i, err)
		}
		// ===============================
		// done:true belongs to the last frame and to no other, or a client
		// either stops early or never stops
		done, _ := frame["done"].(bool)
		if done != (i == len(lines)-1) {
			t.Errorf("frame %d done = %v", i, done)
		}
	}
}

// =============================================================================
//  TestOllamaTagsListsPrefixedNames - the catalogue must be routable as listed
// =============================================================================

func TestOllamaTagsListsPrefixedNames(t *testing.T) {
	srv := newTestServer(t, mockConfig())
	resp, err := srv.Client().Get(srv.URL + "/api/tags")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	var out struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	// ===============================
	// the provider prefix and the :latest tag are what an Ollama client sends
	// straight back to /api/chat, so the listed name must be usable verbatim
	if len(out.Models) != 1 || out.Models[0].Name != "mock/echo:latest" {
		t.Fatalf("models = %+v", out.Models)
	}
}

// =============================================================================
//  TestUnknownModelIs404 - an unroutable name is the caller's mistake
// =============================================================================

// An unknown model is a 404 with a machine-readable code, not a 500.
func TestUnknownModelIs404(t *testing.T) {
	srv := newTestServer(t, mockConfig())
	resp := post(t, srv, "/v1/chat/completions",
		`{"model":"does-not-exist","messages":[{"role":"user","content":"x"}]}`, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
	// ===============================
	// clients branch on the code rather than on the prose
	if !strings.Contains(readAll(t, resp.Body), "model_not_found") {
		t.Error("missing model_not_found code")
	}
}

// =============================================================================
//  TestAPIKeyIsEnforced - a configured key must actually gate the surfaces
// =============================================================================

func TestAPIKeyIsEnforced(t *testing.T) {
	cfg := mockConfig()
	cfg.APIKey = "secret"
	srv := newTestServer(t, cfg)

	// ===============================
	// no key at all must be refused, or the setting buys nothing
	resp := post(t, srv, "/v1/chat/completions",
		`{"model":"echo","messages":[{"role":"user","content":"x"}]}`, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("without key: status = %d, want 401", resp.StatusCode)
	}

	// ===============================
	// and the same request with the key must go through, or the setting locks
	// the user out of their own server
	resp = post(t, srv, "/v1/chat/completions",
		`{"model":"echo","messages":[{"role":"user","content":"x"}]}`,
		map[string]string{"Authorization": "Bearer secret"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("with key: status = %d, want 200", resp.StatusCode)
	}
}

// =============================================================================
//  TestNonLoopbackWithoutKeyIsRejected - an open port must fail closed
// =============================================================================

// Binding beyond loopback without a key would expose the user's subscription
// to anything that can reach the port, so it must fail closed.
func TestNonLoopbackWithoutKeyIsRejected(t *testing.T) {
	cfg := mockConfig()
	cfg.Listen = "0.0.0.0:11434"
	// ===============================
	// the refusal happens at validation, before anything is ever bound
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected validation to reject a public bind with no api_key")
	}
}

// =============================================================================
//  TestHelpPageNeedsNoKeyButTheAPIStillDoes
// =============================================================================

// The help page is static, so a browser must be able to load it before anyone
// has typed a key into it; everything it calls must still be gated.
func TestHelpPageNeedsNoKeyButTheAPIStillDoes(t *testing.T) {
	cfg := mockConfig()
	cfg.APIKey = "secret"
	srv := newTestServer(t, cfg)

	for path, want := range map[string]int{"/help": 200, "/v1/models": 401, "/auth/status": 401} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("%s without a key: %d, want %d", path, resp.StatusCode, want)
		}
	}
}
