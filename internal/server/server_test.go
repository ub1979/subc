package server_test

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/idrak/subc/internal/config"
	"github.com/idrak/subc/internal/server"
)

func newTestServer(t *testing.T, cfg *config.Config) *httptest.Server {
	t.Helper()
	logger := log.New(io.Discard, "", 0)
	reg, err := server.Build(cfg, logger)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	srv := httptest.NewServer(server.Router(cfg, reg, logger))
	t.Cleanup(srv.Close)
	return srv
}

func mockConfig() *config.Config {
	return &config.Config{
		Listen:    "127.0.0.1:0",
		Providers: []config.Provider{{Type: "mock"}},
		Aliases:   map[string]string{"gpt-4o": "mock/echo"},
	}
}

func post(t *testing.T, srv *httptest.Server, path, body string, headers map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func readAll(t *testing.T, r io.Reader) string {
	t.Helper()
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// An alias must resolve, and the response must echo the name the client sent
// rather than the upstream one, since clients match on what they asked for.
func TestOpenAIChatCompletionsResolvesAlias(t *testing.T) {
	srv := newTestServer(t, mockConfig())
	resp := post(t, srv, "/v1/chat/completions",
		`{"model":"gpt-4o","messages":[{"role":"user","content":"hello"}]}`, nil)

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, readAll(t, resp.Body))
	}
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
	if out.Model != "gpt-4o" {
		t.Errorf("model = %q, want the client-facing name", out.Model)
	}
	if out.Choices[0].Message.Content != "You said: hello" {
		t.Errorf("content = %q", out.Choices[0].Message.Content)
	}
	if out.Choices[0].FinishReason != "stop" {
		t.Errorf("finish_reason = %q", out.Choices[0].FinishReason)
	}
}

// The array form of content must be accepted, not just the string form.
func TestOpenAIAcceptsArrayContent(t *testing.T) {
	srv := newTestServer(t, mockConfig())
	resp := post(t, srv, "/v1/chat/completions",
		`{"model":"echo","messages":[{"role":"user","content":[{"type":"text","text":"parts"}]}]}`, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, readAll(t, resp.Body))
	}
	if !strings.Contains(readAll(t, resp.Body), "You said: parts") {
		t.Error("array-form content was not passed through")
	}
}

func TestOpenAIStreamTerminatesWithDone(t *testing.T) {
	srv := newTestServer(t, mockConfig())
	resp := post(t, srv, "/v1/chat/completions",
		`{"model":"echo","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"hi"}]}`, nil)

	body := readAll(t, resp.Body)
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Errorf("content-type = %q", ct)
	}
	if !strings.HasSuffix(strings.TrimSpace(body), "data: [DONE]") {
		t.Errorf("stream did not end with [DONE]:\n%s", body)
	}
	if !strings.Contains(body, `"role":"assistant"`) {
		t.Error("first chunk did not announce the assistant role")
	}
	if !strings.Contains(body, `"finish_reason":"stop"`) {
		t.Error("no terminal chunk carried a finish_reason")
	}
	if !strings.Contains(body, `"usage"`) {
		t.Error("include_usage was requested but no usage chunk was sent")
	}
}

func TestAnthropicMessagesStream(t *testing.T) {
	srv := newTestServer(t, mockConfig())
	resp := post(t, srv, "/v1/messages",
		`{"model":"echo","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"ping"}]}`,
		map[string]string{"anthropic-version": "2023-06-01"})

	body := readAll(t, resp.Body)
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

// max_tokens is mandatory in the Messages API; omitting it is a client bug we
// should name rather than silently defaulting.
func TestAnthropicRequiresMaxTokens(t *testing.T) {
	srv := newTestServer(t, mockConfig())
	resp := post(t, srv, "/v1/messages",
		`{"model":"echo","messages":[{"role":"user","content":"ping"}]}`, nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
	if !strings.Contains(readAll(t, resp.Body), "max_tokens") {
		t.Error("error did not mention max_tokens")
	}
}

// Ollama streams NDJSON, not SSE. Every line must be a standalone JSON object
// and the last one must carry done:true.
func TestOllamaChatStreamsNDJSON(t *testing.T) {
	srv := newTestServer(t, mockConfig())
	resp := post(t, srv, "/api/chat",
		`{"model":"mock/echo:latest","messages":[{"role":"user","content":"yo"}]}`, nil)

	if ct := resp.Header.Get("Content-Type"); ct != "application/x-ndjson" {
		t.Errorf("content-type = %q", ct)
	}
	lines := strings.Split(strings.TrimSpace(readAll(t, resp.Body)), "\n")
	if len(lines) < 2 {
		t.Fatalf("expected several frames, got %d", len(lines))
	}
	for i, line := range lines {
		var frame map[string]any
		if err := json.Unmarshal([]byte(line), &frame); err != nil {
			t.Fatalf("frame %d is not JSON: %v", i, err)
		}
		done, _ := frame["done"].(bool)
		if done != (i == len(lines)-1) {
			t.Errorf("frame %d done = %v", i, done)
		}
	}
}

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
	if len(out.Models) != 1 || out.Models[0].Name != "mock/echo:latest" {
		t.Fatalf("models = %+v", out.Models)
	}
}

// An unknown model is a 404 with a machine-readable code, not a 500.
func TestUnknownModelIs404(t *testing.T) {
	srv := newTestServer(t, mockConfig())
	resp := post(t, srv, "/v1/chat/completions",
		`{"model":"does-not-exist","messages":[{"role":"user","content":"x"}]}`, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
	if !strings.Contains(readAll(t, resp.Body), "model_not_found") {
		t.Error("missing model_not_found code")
	}
}

func TestAPIKeyIsEnforced(t *testing.T) {
	cfg := mockConfig()
	cfg.APIKey = "secret"
	srv := newTestServer(t, cfg)

	resp := post(t, srv, "/v1/chat/completions",
		`{"model":"echo","messages":[{"role":"user","content":"x"}]}`, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("without key: status = %d, want 401", resp.StatusCode)
	}

	resp = post(t, srv, "/v1/chat/completions",
		`{"model":"echo","messages":[{"role":"user","content":"x"}]}`,
		map[string]string{"Authorization": "Bearer secret"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("with key: status = %d, want 200", resp.StatusCode)
	}
}

// Binding beyond loopback without a key would expose the user's subscription
// to anything that can reach the port, so it must fail closed.
func TestNonLoopbackWithoutKeyIsRejected(t *testing.T) {
	cfg := mockConfig()
	cfg.Listen = "0.0.0.0:11434"
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected validation to reject a public bind with no api_key")
	}
}
