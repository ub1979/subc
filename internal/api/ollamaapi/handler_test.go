// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/ollamaapi/handler_test.go
// Purpose       : Exercises the Ollama surface with a scripted provider
// =============================================================================

package ollamaapi

import (
	// ===============================
	// standard library
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	// ===============================
	// own packages
	"github.com/idrak/subc/internal/core"
	"github.com/idrak/subc/internal/provider"
	"github.com/idrak/subc/internal/provider/scripted"
)

// =============================================================================
//  helpers
// =============================================================================

func newServer(t *testing.T, p *scripted.Provider) *httptest.Server {
	t.Helper()
	reg := provider.NewRegistry()
	reg.Register(p)
	mux := http.NewServeMux()
	(&Handler{Registry: reg}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func do(t *testing.T, srv *httptest.Server, method, path, body string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

// ndjson decodes a body the way an Ollama client does: one JSON value per line
func ndjson(t *testing.T, body string) []map[string]any {
	t.Helper()
	var out []map[string]any
	sc := bufio.NewScanner(strings.NewReader(body))
	for sc.Scan() {
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("line is not JSON: %q", sc.Text())
		}
		out = append(out, m)
	}
	return out
}

func text(parts ...string) []core.Event {
	var ev []core.Event
	for _, p := range parts {
		ev = append(ev, core.Event{Kind: core.EventTextDelta, Text: p})
	}
	return append(ev, core.Event{Kind: core.EventDone, StopReason: core.StopEnd, Usage: core.Usage{InputTokens: 4, OutputTokens: 6}})
}

const chatBody = `{"model":"scripted/echo","messages":[{"role":"user","content":"hi"}]`

// =============================================================================
//  /api/chat
// =============================================================================

func TestChatStreamsNDJSONByDefault(t *testing.T) {
	srv := newServer(t, &scripted.Provider{Events: text("Hel", "lo")})
	resp, body := do(t, srv, "POST", "/api/chat", chatBody+`}`)

	// ===============================
	// Ollama clients read this with a JSON decoder in a loop, so the type must
	// be NDJSON and not SSE
	if ct := resp.Header.Get("Content-Type"); ct != "application/x-ndjson" {
		t.Errorf("content-type = %q", ct)
	}
	fr := ndjson(t, body)
	if len(fr) != 3 {
		t.Fatalf("frames = %v", fr)
	}
	var got string
	for _, f := range fr[:2] {
		if f["done"] != false {
			t.Errorf("early frame marked done: %v", f)
		}
		got += f["message"].(map[string]any)["content"].(string)
	}
	if got != "Hello" {
		t.Errorf("assembled = %q", got)
	}
	final := fr[2]
	if final["done"] != true || final["done_reason"] != "stop" || final["prompt_eval_count"] != float64(4) || final["eval_count"] != float64(6) {
		t.Errorf("final = %v", final)
	}
	if final["model"] != "scripted/echo" {
		t.Errorf("model = %v", final["model"])
	}
}

func TestChatBlockingWhenStreamFalse(t *testing.T) {
	srv := newServer(t, &scripted.Provider{Events: text("Hel", "lo")})
	resp, body := do(t, srv, "POST", "/api/chat", chatBody+`,"stream":false}`)
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("content-type = %q", ct)
	}
	fr := ndjson(t, body)
	if len(fr) != 1 || fr[0]["done"] != true || fr[0]["message"].(map[string]any)["content"] != "Hello" {
		t.Errorf("body = %s", body)
	}
}

func TestChatLengthStopReason(t *testing.T) {
	srv := newServer(t, &scripted.Provider{Events: []core.Event{
		{Kind: core.EventTextDelta, Text: "x"}, {Kind: core.EventDone, StopReason: core.StopLength},
	}})
	_, body := do(t, srv, "POST", "/api/chat", chatBody+`,"stream":false}`)
	if fr := ndjson(t, body); fr[0]["done_reason"] != "length" {
		t.Errorf("done_reason = %v", fr[0]["done_reason"])
	}
}

func TestChatToolCallsArriveInFinalFrame(t *testing.T) {
	srv := newServer(t, &scripted.Provider{Events: []core.Event{
		{Kind: core.EventToolCallStart, Index: 0, ToolName: "calc"},
		{Kind: core.EventToolCallDelta, Index: 0, ArgsDelta: `{"e":`},
		{Kind: core.EventToolCallDelta, Index: 0, ArgsDelta: `"2+2"}`},
		{Kind: core.EventToolCallEnd, Index: 0},
		{Kind: core.EventToolCallStart, Index: 1, ToolName: "noargs"},
		{Kind: core.EventToolCallEnd, Index: 1},
		{Kind: core.EventDone, StopReason: core.StopToolUse},
	}})

	// ===============================
	// the same turn, streamed and blocking, must carry identical tool calls
	for _, stream := range []string{"true", "false"} {
		_, body := do(t, srv, "POST", "/api/chat", chatBody+`,"stream":`+stream+`}`)
		fr := ndjson(t, body)
		final := fr[len(fr)-1]
		calls := final["message"].(map[string]any)["tool_calls"].([]any)
		if len(calls) != 2 {
			t.Fatalf("stream=%s: calls = %v", stream, calls)
		}
		f0 := calls[0].(map[string]any)["function"].(map[string]any)
		f1 := calls[1].(map[string]any)["function"].(map[string]any)
		// arguments are a JSON object, not a string, in Ollama's format
		if f0["name"] != "calc" || f0["arguments"].(map[string]any)["e"] != "2+2" {
			t.Errorf("stream=%s: first call = %v", stream, f0)
		}
		if f1["name"] != "noargs" || len(f1["arguments"].(map[string]any)) != 0 {
			t.Errorf("stream=%s: second call = %v", stream, f1)
		}
	}
}

func TestChatThinkingFrames(t *testing.T) {
	srv := newServer(t, &scripted.Provider{Events: []core.Event{
		{Kind: core.EventThinkingDelta, Text: "hmm"},
		{Kind: core.EventDone},
	}})
	_, body := do(t, srv, "POST", "/api/chat", chatBody+`}`)
	if fr := ndjson(t, body); fr[0]["message"].(map[string]any)["thinking"] != "hmm" {
		t.Errorf("frames = %v", fr)
	}
}

func TestChatStreamErrorFrame(t *testing.T) {
	srv := newServer(t, &scripted.Provider{Events: []core.Event{
		{Kind: core.EventTextDelta, Text: "x"},
		{Kind: core.EventError, Err: core.Errorf(502, "boom", "upstream died")},
	}})
	_, body := do(t, srv, "POST", "/api/chat", chatBody+`}`)
	fr := ndjson(t, body)
	last := fr[len(fr)-1]
	if last["error"] != "upstream died" || last["done"] != true {
		t.Errorf("last = %v", last)
	}
}

// =============================================================================
//  /api/generate
// =============================================================================

func TestGenerateUsesResponseField(t *testing.T) {
	p := &scripted.Provider{Events: text("Hi", "!")}
	srv := newServer(t, p)

	_, body := do(t, srv, "POST", "/api/generate", `{"model":"scripted/echo","prompt":"say hi","system":"be nice","options":{"temperature":0.1,"num_predict":12,"stop":["X"]}}`)
	fr := ndjson(t, body)
	if fr[0]["response"] != "Hi" || fr[len(fr)-1]["done"] != true {
		t.Errorf("frames = %v", fr)
	}

	// ===============================
	// the options block lands on the canonical request
	got := p.Last()
	if got.Temperature == nil || *got.Temperature != 0.1 || got.MaxTokens != 12 || got.Stop[0] != "X" {
		t.Errorf("options not applied: %+v", got)
	}
	if len(got.System) != 1 || got.System[0].Text != "be nice" {
		t.Errorf("system = %+v", got.System)
	}

	_, body = do(t, srv, "POST", "/api/generate", `{"model":"scripted/echo","prompt":"x","stream":false}`)
	if fr := ndjson(t, body); fr[0]["response"] != "Hi!" {
		t.Errorf("blocking = %s", body)
	}
}

func TestGenerateRejectsEmptyPrompt(t *testing.T) {
	resp, body := do(t, newServer(t, &scripted.Provider{}), "POST", "/api/generate", `{"model":"scripted/echo","prompt":""}`)
	if resp.StatusCode != 400 || !strings.Contains(body, "prompt must not be empty") {
		t.Errorf("%d %s", resp.StatusCode, body)
	}
}

// =============================================================================
//  Errors before the stream starts
// =============================================================================

func TestErrorsAreBareErrorObjects(t *testing.T) {
	cases := []struct {
		name, path, body string
		prov             *scripted.Provider
		status           int
	}{
		{"malformed", "/api/chat", `{nope`, &scripted.Provider{}, 400},
		{"no messages", "/api/chat", `{"model":"scripted/echo","messages":[]}`, &scripted.Provider{}, 400},
		{"unknown model", "/api/chat", `{"model":"zzz","messages":[{"role":"user","content":"x"}]}`, &scripted.Provider{}, 404},
		{"bad image", "/api/chat", `{"model":"scripted/echo","messages":[{"role":"user","content":"x","images":["!!"]}]}`, &scripted.Provider{}, 400},
		{"provider failure", "/api/chat", chatBody + `}`, &scripted.Provider{Err: core.Errorf(503, "down", "provider down")}, 503},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			resp, body := do(t, newServer(t, c.prov), "POST", c.path, c.body)
			var out map[string]any
			json.Unmarshal([]byte(body), &out)
			if resp.StatusCode != c.status || out["error"] == nil || out["error"] == "" {
				t.Errorf("status=%d body=%s", resp.StatusCode, body)
			}
		})
	}
}

func TestModelManagementIsNotSupported(t *testing.T) {
	srv := newServer(t, &scripted.Provider{})
	for _, r := range [][2]string{{"POST", "/api/pull"}, {"POST", "/api/push"}, {"POST", "/api/create"}, {"DELETE", "/api/delete"}, {"POST", "/api/copy"}} {
		resp, body := do(t, srv, r[0], r[1], `{}`)
		if resp.StatusCode != 501 || !strings.Contains(body, "not supported") {
			t.Errorf("%s %s: %d %s", r[0], r[1], resp.StatusCode, body)
		}
	}
}

// =============================================================================
//  Request translation - toCore
// =============================================================================

func decodeChat(t *testing.T, js string) *core.Request {
	t.Helper()
	var r chatRequest
	if err := json.Unmarshal([]byte(js), &r); err != nil {
		t.Fatal(err)
	}
	out, err := r.toCore()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestToCoreConversation(t *testing.T) {
	out := decodeChat(t, `{"model":"m","format":"json","options":{"num_predict":0,"temperature":0.4},"messages":[
		{"role":"system","content":"sys"},
		{"role":"user","content":"look","images":["YWJj","data:image/jpeg;base64,YWJj"]},
		{"role":"assistant","content":"","tool_calls":[{"function":{"name":"calc","arguments":{"a":1}}},{"function":{"name":"noargs"}}]},
		{"role":"tool","tool_name":"calc","content":"2"},
		{"role":"assistant","content":""}
	]}`)

	// ===============================
	// streaming is the default in this API, the opposite of most others
	if !out.Stream {
		t.Error("stream should default to true")
	}
	// ===============================
	// a non-positive num_predict means "no limit", not zero tokens
	if out.MaxTokens != 0 || out.Temperature == nil {
		t.Errorf("max=%d temp=%v", out.MaxTokens, out.Temperature)
	}
	// ===============================
	// format:"json" has no upstream equivalent, so it becomes an instruction
	if len(out.System) != 2 || !strings.Contains(out.System[1].Text, "valid JSON") {
		t.Errorf("system = %+v", out.System)
	}
	if len(out.Messages) != 3 {
		t.Fatalf("messages = %+v", out.Messages)
	}
	imgs := out.Messages[0].Content
	if len(imgs) != 3 || imgs[1].MediaType != "image/png" || imgs[2].MediaType != "image/jpeg" || string(imgs[2].Data) != "abc" {
		t.Errorf("images = %+v", imgs)
	}
	calls := out.Messages[1].Content
	if len(calls) != 2 || calls[0].ToolArgs != `{"a":1}` || calls[1].ToolArgs != "{}" || calls[0].ToolCallID == "" {
		t.Errorf("calls = %+v", calls)
	}
	// ===============================
	// Ollama results are keyed by tool name, not by call id
	if res := out.Messages[2]; res.Role != core.RoleTool || res.Content[0].ToolCallID != "calc" || res.Content[0].ToolResult != "2" {
		t.Errorf("result = %+v", res)
	}
}

func TestToCoreExplicitStreamFalseAndTools(t *testing.T) {
	out := decodeChat(t, `{"model":"m","stream":false,"messages":[{"role":"user","content":"x"}],
		"tools":[{"type":"function","function":{"name":"t","description":"d","parameters":{"type":"object"}}}]}`)
	if out.Stream || len(out.Tools) != 1 || out.Tools[0].Name != "t" || out.Tools[0].Description != "d" {
		t.Errorf("out = %+v", out)
	}
}

func TestUserPartsMalformedDataURLIsSkipped(t *testing.T) {
	parts, err := userParts("hi", []string{"data:image/png;base64"})
	if err != nil || len(parts) != 1 {
		t.Errorf("parts=%+v err=%v", parts, err)
	}
}

// =============================================================================
//  Discovery endpoints
// =============================================================================

func TestTagsListsPrefixedNames(t *testing.T) {
	_, body := do(t, newServer(t, &scripted.Provider{}), "GET", "/api/tags", "")
	var out struct {
		Models []struct{ Name, Model string }
	}
	json.Unmarshal([]byte(body), &out)
	if len(out.Models) != 1 || out.Models[0].Name != "scripted/echo:latest" || out.Models[0].Model != out.Models[0].Name {
		t.Errorf("tags = %s", body)
	}
}

func TestShowReportsCapabilities(t *testing.T) {
	srv := newServer(t, &scripted.Provider{})
	_, body := do(t, srv, "POST", "/api/show", `{"model":"scripted/echo"}`)
	var out struct {
		Capabilities []string
		ModelInfo    map[string]any `json:"model_info"`
	}
	json.Unmarshal([]byte(body), &out)
	if strings.Join(out.Capabilities, ",") != "completion,tools,vision" || out.ModelInfo["general.context_length"] != float64(1000) {
		t.Errorf("show = %s", body)
	}
	// the legacy "name" field is accepted in place of "model"
	if resp, _ := do(t, srv, "POST", "/api/show", `{"name":"scripted/echo"}`); resp.StatusCode != 200 {
		t.Errorf("name field: %d", resp.StatusCode)
	}
	if resp, _ := do(t, srv, "POST", "/api/show", `{"model":"nope"}`); resp.StatusCode != 404 {
		t.Errorf("unknown: %d", resp.StatusCode)
	}
}

func TestVersionAndPs(t *testing.T) {
	srv := newServer(t, &scripted.Provider{})
	if _, body := do(t, srv, "GET", "/api/version", ""); !strings.Contains(body, reportedVersion) {
		t.Errorf("version = %s", body)
	}
	if _, body := do(t, srv, "GET", "/api/ps", ""); !strings.Contains(body, `"models":[]`) {
		t.Errorf("ps = %s", body)
	}
}
