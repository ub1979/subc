// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/codex/chat_test.go
// Purpose       : Exercises one whole Codex turn against a fake backend
// =============================================================================

package codex

import (
	// ===============================
	// standard library
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/core"
)

// =============================================================================
//  writeAuth - a credential on disk that the adapter will accept as it stands
// =============================================================================

// writeAuth creates a credential file with a far-future expiry so the adapter
// never attempts a refresh during the test.
func writeAuth(t *testing.T) string {
	t.Helper()

	// ===============================
	// a temp dir so the test never reads or writes the developer's real
	// ~/.codex/auth.json
	dir := t.TempDir()
	path := filepath.Join(dir, "auth.json")

	// ===============================
	// written in the Codex CLI's own file shape, because reading that shape
	// unchanged is exactly what this adapter promises
	body := `{"OPENAI_API_KEY":null,"tokens":{"id_token":"","access_token":"test-token","refresh_token":"r","account_id":"acct_1"},"last_refresh":"` +
		time.Now().UTC().Format(time.RFC3339) + `"}`

	// ===============================
	// 0600 mirrors how a real credential is stored, and keeps the test honest
	// about the permissions it expects
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// =============================================================================
//  TestChatTranslatesUpstreamStream - headers out, canonical events back
// =============================================================================

// End-to-end over a fake backend: the adapter must send the right headers and
// translate the Responses event stream into canonical events.
func TestChatTranslatesUpstreamStream(t *testing.T) {
	// ===============================
	// the handshake headers are the fragile part of this adapter, so they are
	// captured off the wire rather than trusted
	var gotAuth, gotAccount, gotOriginator string

	// ===============================
	// a recorded stream that mixes text with a tool call, which is the case
	// where the dense tool indexing in the pump actually matters
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotAccount = r.Header.Get("chatgpt-account-id")
		gotOriginator = r.Header.Get("originator")

		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		// ===============================
		// flushing after every event is what makes this behave like a real
		// stream instead of one buffered response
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

	// ===============================
	// pointing BackendURL at the fake server is the whole reason that option
	// exists; the credential comes from the file written above
	p := New(Options{BackendURL: backend.URL, AuthPath: writeAuth(t)})

	stream, err := p.Chat(context.Background(), &core.Request{
		Model:    "gpt-5",
		Messages: []core.Message{{Role: core.RoleUser, Content: []core.Part{core.TextPart("hi")}}},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}

	// ===============================
	// collecting drains the stream to a single response, which is the path a
	// non-streaming caller takes
	resp, err := core.Collect(stream)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}

	// ===============================
	// the bearer token has to come from the file, not from anywhere else
	if gotAuth != "Bearer test-token" {
		t.Errorf("Authorization = %q", gotAuth)
	}

	// ===============================
	// the backend rejects a subscription call that does not echo the account
	// id back, so a missing header here is a live outage
	if gotAccount != "acct_1" {
		t.Errorf("chatgpt-account-id = %q", gotAccount)
	}

	// ===============================
	// the Codex path is gated on a recognised originator
	if gotOriginator != originator {
		t.Errorf("originator = %q", gotOriginator)
	}

	// ===============================
	// the two text deltas must join with nothing between them
	if resp.Text != "Hello world" {
		t.Errorf("text = %q", resp.Text)
	}

	// ===============================
	// argument deltas have to be concatenated into one valid JSON object, or
	// the caller cannot run the tool
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Args != `{"e":"2+2"}` {
		t.Errorf("tool calls = %+v", resp.ToolCalls)
	}

	// ===============================
	// the id is what pairs the caller's result back to this call
	if resp.ToolCalls[0].ID != "call_9" {
		t.Errorf("tool call id = %q", resp.ToolCalls[0].ID)
	}

	// ===============================
	// a turn that ended on a tool call must say so, or the caller stops
	// instead of running the tool and continuing
	if resp.StopReason != core.StopToolUse {
		t.Errorf("stop reason = %q", resp.StopReason)
	}

	// ===============================
	// reasoning tokens are billed but invisible, so they have to survive the
	// translation on their own
	if resp.Usage.InputTokens != 11 || resp.Usage.ReasoningTokens != 3 {
		t.Errorf("usage = %+v", resp.Usage)
	}
}

// =============================================================================
//  TestChatRejectsTruncatedStream - a dropped connection is not an answer
// =============================================================================

// A stream that stops before response.completed must be reported as an error,
// not silently returned as a short but successful answer.
func TestChatRejectsTruncatedStream(t *testing.T) {
	// ===============================
	// one delta and then the handler returns, which closes the body exactly
	// the way a dropped upstream connection would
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

	// ===============================
	// the request itself succeeds; the truncation is only visible once the
	// stream is drained
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if _, err := core.Collect(stream); err == nil {
		t.Fatal("expected an error for a truncated stream")
	}
}

// =============================================================================
//  TestChatSurfacesUpstreamStatus - a rate limit must stay a rate limit
// =============================================================================

// An upstream 429 must surface as a retryable rate-limit error with its status
// preserved, so the API surface can return 429 rather than 500.
func TestChatSurfacesUpstreamStatus(t *testing.T) {
	// ===============================
	// the error body carries a message worth passing on, which is why the
	// adapter reads it instead of reporting the status alone
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]string{"message": "usage limit reached", "code": "rate_limit_exceeded"},
		})
	}))
	defer backend.Close()

	// ===============================
	// a 4xx is refused before any stream exists, so the failure arrives from
	// Chat rather than from collecting
	p := New(Options{BackendURL: backend.URL, AuthPath: writeAuth(t)})
	_, err := p.Chat(context.Background(), &core.Request{
		Model:    "gpt-5",
		Messages: []core.Message{{Role: core.RoleUser, Content: []core.Part{core.TextPart("hi")}}},
	})
	if err == nil {
		t.Fatal("expected an error")
	}

	// ===============================
	// status and retryability are what the API surface branches on; losing
	// either turns a throttle into an apparent server fault
	ce := core.AsError(err)
	if ce.Status != http.StatusTooManyRequests || !ce.Retryable {
		t.Fatalf("error = %+v", ce)
	}

	// ===============================
	// the upstream wording reaches the caller unchanged, because it is the
	// only thing that says which limit was hit
	if ce.Message != "usage limit reached" {
		t.Errorf("message = %q", ce.Message)
	}
}
