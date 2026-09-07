package codex

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/idrak/subc/internal/core"
)

// writeAuth creates a credential file with a far-future expiry so the adapter
// never attempts a refresh during the test.
func writeAuth(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "auth.json")
	body := `{"OPENAI_API_KEY":null,"tokens":{"id_token":"","access_token":"test-token","refresh_token":"r","account_id":"acct_1"},"last_refresh":"` +
		time.Now().UTC().Format(time.RFC3339) + `"}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestBuildRequestShapesResponsesPayload(t *testing.T) {
	temp := 0.4
	req := &core.Request{
		Model:           "gpt-5",
		System:          []core.Part{core.TextPart("be terse")},
		Temperature:     &temp,
		MaxTokens:       512,
		ReasoningEffort: "high",
		Messages: []core.Message{
			{Role: core.RoleUser, Content: []core.Part{core.TextPart("what is 2+2")}},
			{Role: core.RoleAssistant, Content: []core.Part{
				core.TextPart("checking"),
				{Kind: core.PartToolCall, ToolCallID: "call_1", ToolName: "calc", ToolArgs: `{"e":"2+2"}`},
			}},
			{Role: core.RoleTool, Content: []core.Part{
				{Kind: core.PartToolResult, ToolCallID: "call_1", ToolResult: "4"},
			}},
		},
		Tools: []core.Tool{{Name: "calc", Description: "arithmetic"}},
	}

	out, err := buildRequest(req, "gpt-5", "PREAMBLE")
	if err != nil {
		t.Fatalf("buildRequest: %v", err)
	}

	if out.Instructions != "PREAMBLE\n\nbe terse" {
		t.Errorf("instructions = %q", out.Instructions)
	}
	if !out.Stream || out.Store {
		t.Errorf("stream=%v store=%v; want stream on and store off", out.Stream, out.Store)
	}
	if out.Reasoning == nil || out.Reasoning.Effort != "high" {
		t.Errorf("reasoning = %+v", out.Reasoning)
	}

	// user message, assistant message, function_call, function_call_output
	if len(out.Input) != 4 {
		t.Fatalf("got %d input items: %+v", len(out.Input), out.Input)
	}
	if out.Input[0].Content[0].Type != "input_text" {
		t.Errorf("user text type = %q, want input_text", out.Input[0].Content[0].Type)
	}
	if out.Input[1].Content[0].Type != "output_text" {
		t.Errorf("assistant text type = %q, want output_text", out.Input[1].Content[0].Type)
	}
	if out.Input[2].Type != "function_call" || out.Input[2].CallID != "call_1" {
		t.Errorf("tool call item = %+v", out.Input[2])
	}
	if out.Input[3].Type != "function_call_output" || out.Input[3].Output != "4" {
		t.Errorf("tool result item = %+v", out.Input[3])
	}

	// A tool with no schema must still send a valid object schema.
	if string(out.Tools[0].Parameters) != string(emptySchema) {
		t.Errorf("tool parameters = %s", out.Tools[0].Parameters)
	}
}

// End-to-end over a fake backend: the adapter must send the right headers and
// translate the Responses event stream into canonical events.
func TestChatTranslatesUpstreamStream(t *testing.T) {
	var gotAuth, gotAccount, gotOriginator string

	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotAccount = r.Header.Get("chatgpt-account-id")
		gotOriginator = r.Header.Get("originator")

		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		f := w.(http.Flusher)
		for _, line := range []string{
			`{"type":"response.created"}`,
			`{"type":"response.output_text.delta","delta":"Hello"}`,
			`{"type":"response.output_text.delta","delta":" world"}`,
			`{"type":"response.output_item.added","output_index":1,"item":{"type":"function_call","name":"calc","call_id":"call_9"}}`,
			`{"type":"response.function_call_arguments.delta","output_index":1,"delta":"{\"e\":"}`,
			`{"type":"response.function_call_arguments.delta","output_index":1,"delta":"\"2+2\"}"}`,
			`{"type":"response.output_item.done","output_index":1,"item":{"type":"function_call","name":"calc","call_id":"call_9"}}`,
			`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":11,"output_tokens":7,"output_tokens_details":{"reasoning_tokens":3}}}}`,
		} {
			w.Write([]byte("data: " + line + "\n\n"))
			f.Flush()
		}
	}))
	defer backend.Close()

	p := New(Options{BackendURL: backend.URL, AuthPath: writeAuth(t)})

	stream, err := p.Chat(context.Background(), &core.Request{
		Model:    "gpt-5",
		Messages: []core.Message{{Role: core.RoleUser, Content: []core.Part{core.TextPart("hi")}}},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}

	resp, err := core.Collect(stream)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}

	if gotAuth != "Bearer test-token" {
		t.Errorf("Authorization = %q", gotAuth)
	}
	if gotAccount != "acct_1" {
		t.Errorf("chatgpt-account-id = %q", gotAccount)
	}
	if gotOriginator != originator {
		t.Errorf("originator = %q", gotOriginator)
	}
	if resp.Text != "Hello world" {
		t.Errorf("text = %q", resp.Text)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Args != `{"e":"2+2"}` {
		t.Errorf("tool calls = %+v", resp.ToolCalls)
	}
	if resp.ToolCalls[0].ID != "call_9" {
		t.Errorf("tool call id = %q", resp.ToolCalls[0].ID)
	}
	if resp.StopReason != core.StopToolUse {
		t.Errorf("stop reason = %q", resp.StopReason)
	}
	if resp.Usage.InputTokens != 11 || resp.Usage.ReasoningTokens != 3 {
		t.Errorf("usage = %+v", resp.Usage)
	}
}

// A stream that stops before response.completed must be reported as an error,
// not silently returned as a short but successful answer.
func TestChatRejectsTruncatedStream(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte(`data: {"type":"response.output_text.delta","delta":"partial"}` + "\n\n"))
	}))
	defer backend.Close()

	p := New(Options{BackendURL: backend.URL, AuthPath: writeAuth(t)})
	stream, err := p.Chat(context.Background(), &core.Request{
		Model:    "gpt-5",
		Messages: []core.Message{{Role: core.RoleUser, Content: []core.Part{core.TextPart("hi")}}},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if _, err := core.Collect(stream); err == nil {
		t.Fatal("expected an error for a truncated stream")
	}
}

// An upstream 429 must surface as a retryable rate-limit error with its status
// preserved, so the API surface can return 429 rather than 500.
func TestChatSurfacesUpstreamStatus(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]string{"message": "usage limit reached", "code": "rate_limit_exceeded"},
		})
	}))
	defer backend.Close()

	p := New(Options{BackendURL: backend.URL, AuthPath: writeAuth(t)})
	_, err := p.Chat(context.Background(), &core.Request{
		Model:    "gpt-5",
		Messages: []core.Message{{Role: core.RoleUser, Content: []core.Part{core.TextPart("hi")}}},
	})
	if err == nil {
		t.Fatal("expected an error")
	}
	ce := core.AsError(err)
	if ce.Status != http.StatusTooManyRequests || !ce.Retryable {
		t.Fatalf("error = %+v", ce)
	}
	if ce.Message != "usage limit reached" {
		t.Errorf("message = %q", ce.Message)
	}
}
