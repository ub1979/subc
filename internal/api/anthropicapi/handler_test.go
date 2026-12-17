// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/anthropicapi/handler_test.go
// Purpose       : Exercises the Anthropic Messages surface with a scripted provider
// =============================================================================

package anthropicapi

import (
	// ===============================
	// standard library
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
	reg.Alias("claude-x", "scripted/echo")
	mux := http.NewServeMux()
	(&Handler{Registry: reg}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func post(t *testing.T, srv *httptest.Server, body string) (int, string) {
	t.Helper()
	resp, err := http.Post(srv.URL+"/v1/messages", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

const simple = `{"model":"claude-x","max_tokens":50,"messages":[{"role":"user","content":"hi"}]`

// frame is one parsed SSE event
type frame struct {
	Event string
	Data  map[string]any
}

// frames parses an SSE body into its events, in order
func frames(body string) []frame {
	var out []frame
	for _, chunk := range strings.Split(strings.TrimSpace(body), "\n\n") {
		var f frame
		for _, line := range strings.Split(chunk, "\n") {
			switch {
			case strings.HasPrefix(line, "event: "):
				f.Event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &f.Data)
			}
		}
		out = append(out, f)
	}
	return out
}

func events(fs []frame) []string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Event)
	}
	return out
}

// =============================================================================
//  Blocking responses
// =============================================================================

func TestBlockingTextAndToolResponse(t *testing.T) {
	p := &scripted.Provider{Events: []core.Event{
		{Kind: core.EventTextDelta, Text: "Let me "},
		{Kind: core.EventTextDelta, Text: "check."},
		{Kind: core.EventToolCallStart, Index: 0, ToolCallID: "toolu_1", ToolName: "calc"},
		{Kind: core.EventToolCallDelta, Index: 0, ArgsDelta: `{"e":"2+2"}`},
		{Kind: core.EventToolCallEnd, Index: 0},
		{Kind: core.EventDone, StopReason: core.StopToolUse, Usage: core.Usage{InputTokens: 7, OutputTokens: 4}},
	}}
	status, body := post(t, newServer(t, p), simple+`}`)
	if status != 200 {
		t.Fatalf("status %d: %s", status, body)
	}
	var out struct {
		Type, Role, Model string
		StopReason        string `json:"stop_reason"`
		Content           []map[string]any
		Usage             map[string]float64
	}
	json.Unmarshal([]byte(body), &out)
	if out.Type != "message" || out.Role != "assistant" || out.Model != "claude-x" || out.StopReason != "tool_use" {
		t.Errorf("envelope = %+v", out)
	}
	if len(out.Content) != 2 || out.Content[0]["text"] != "Let me check." || out.Content[1]["type"] != "tool_use" {
		t.Fatalf("content = %v", out.Content)
	}
	// ===============================
	// tool input is JSON, not a string containing JSON
	in, _ := out.Content[1]["input"].(map[string]any)
	if in["e"] != "2+2" || out.Content[1]["id"] != "toolu_1" {
		t.Errorf("tool_use = %v", out.Content[1])
	}
	if out.Usage["input_tokens"] != 7 || out.Usage["output_tokens"] != 4 {
		t.Errorf("usage = %v", out.Usage)
	}
}

func TestBlockingEmptyAnswerHasEmptyContentArray(t *testing.T) {
	p := &scripted.Provider{Events: []core.Event{{Kind: core.EventDone, StopReason: core.StopLength}}}
	_, body := post(t, newServer(t, p), simple+`}`)
	// ===============================
	// content must be [] rather than null, which SDKs iterate over
	if !strings.Contains(body, `"content":[]`) || !strings.Contains(body, `"stop_reason":"max_tokens"`) {
		t.Errorf("body = %s", body)
	}
}

// =============================================================================
//  Streaming responses
// =============================================================================

func TestStreamTextSequence(t *testing.T) {
	p := &scripted.Provider{Events: []core.Event{
		{Kind: core.EventTextDelta, Text: "Hel"},
		{Kind: core.EventTextDelta, Text: "lo"},
		{Kind: core.EventDone, StopReason: core.StopEnd, Usage: core.Usage{OutputTokens: 2}},
	}}
	_, body := post(t, newServer(t, p), simple+`,"stream":true}`)
	fs := frames(body)

	want := []string{"message_start", "content_block_start", "content_block_delta", "content_block_delta", "content_block_stop", "message_delta", "message_stop"}
	got := events(fs)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("events\n got %v\nwant %v", got, want)
	}
	md := fs[5].Data
	if md["delta"].(map[string]any)["stop_reason"] != "end_turn" || md["usage"].(map[string]any)["output_tokens"] != float64(2) {
		t.Errorf("message_delta = %v", md)
	}
}

func TestStreamToolCallSequence(t *testing.T) {
	p := &scripted.Provider{Events: []core.Event{
		{Kind: core.EventTextDelta, Text: "ok"},
		{Kind: core.EventToolCallStart, Index: 0, ToolCallID: "toolu_1", ToolName: "calc"},
		{Kind: core.EventToolCallDelta, Index: 0, ArgsDelta: `{"a":`},
		{Kind: core.EventToolCallDelta, Index: 0, ArgsDelta: `1}`},
		{Kind: core.EventToolCallEnd, Index: 0},
		{Kind: core.EventDone, StopReason: core.StopToolUse},
	}}
	_, body := post(t, newServer(t, p), simple+`,"stream":true}`)
	fs := frames(body)

	// ===============================
	// every content block that opens must close exactly once, in order, with
	// no stop for a block that was never opened or was already closed: SDKs
	// accumulate by index and a stray stop corrupts or crashes them
	open := map[float64]bool{}
	var args strings.Builder
	for _, f := range fs {
		idx, _ := f.Data["index"].(float64)
		switch f.Event {
		case "content_block_start":
			if open[idx] {
				t.Errorf("block %v started twice", idx)
			}
			open[idx] = true
		case "content_block_stop":
			if !open[idx] {
				t.Errorf("content_block_stop for block %v that is not open\nevents: %v", idx, events(fs))
			}
			open[idx] = false
		case "content_block_delta":
			if d := f.Data["delta"].(map[string]any); d["type"] == "input_json_delta" {
				args.WriteString(d["partial_json"].(string))
			}
		}
	}
	for idx, isOpen := range open {
		if isOpen {
			t.Errorf("block %v never closed", idx)
		}
	}
	if args.String() != `{"a":1}` {
		t.Errorf("args = %q", args.String())
	}
	if last := fs[len(fs)-1].Event; last != "message_stop" {
		t.Errorf("last event = %q", last)
	}
}

func TestStreamErrorEvent(t *testing.T) {
	p := &scripted.Provider{Events: []core.Event{
		{Kind: core.EventTextDelta, Text: "x"},
		{Kind: core.EventError, Err: &core.Error{Status: 529, Type: "overloaded_error", Message: "busy"}},
	}}
	_, body := post(t, newServer(t, p), simple+`,"stream":true}`)
	fs := frames(body)
	last := fs[len(fs)-1]
	if last.Event != "error" || last.Data["error"].(map[string]any)["type"] != "overloaded_error" {
		t.Errorf("last = %+v", last)
	}
	for _, f := range fs {
		if f.Event == "message_stop" {
			t.Error("a failed turn must not end with message_stop")
		}
	}
}

// =============================================================================
//  Errors before the stream starts
// =============================================================================

func TestErrorShapes(t *testing.T) {
	cases := []struct {
		name   string
		prov   *scripted.Provider
		body   string
		status int
		typ    string
	}{
		{"malformed", &scripted.Provider{}, `{nope`, 400, "invalid_request_error"},
		{"missing max_tokens", &scripted.Provider{}, `{"model":"claude-x","messages":[{"role":"user","content":"x"}]}`, 400, "invalid_request_error"},
		{"empty messages", &scripted.Provider{}, `{"model":"claude-x","max_tokens":5,"messages":[]}`, 400, "invalid_request_error"},
		{"unknown model", &scripted.Provider{}, `{"model":"zzz","max_tokens":5,"messages":[{"role":"user","content":"x"}]}`, 404, "not_found_error"},
		{"bad image", &scripted.Provider{}, `{"model":"claude-x","max_tokens":5,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","data":"!!"}}]}]}`, 400, "invalid_request_error"},
		{"rate limit", &scripted.Provider{Err: core.Errorf(429, "slow", "slow")}, simple + `}`, 429, "rate_limit_error"},
		{"auth", &scripted.Provider{Err: core.Errorf(401, "cred", "sign in")}, simple + `}`, 401, "authentication_error"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			status, body := post(t, newServer(t, c.prov), c.body)
			var out struct {
				Type  string
				Error map[string]string
			}
			json.Unmarshal([]byte(body), &out)
			if status != c.status || out.Type != "error" || out.Error["type"] != c.typ || out.Error["message"] == "" {
				t.Errorf("status=%d body=%s", status, body)
			}
		})
	}
}

// =============================================================================
//  Request translation - toCore
// =============================================================================

func decodeReq(t *testing.T, js string) *core.Request {
	t.Helper()
	var r messagesRequest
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
	out := decodeReq(t, `{"model":"m","max_tokens":9,"stop_sequences":["S"],
		"system":[{"type":"text","text":"a"},{"type":"text","text":"b"}],
		"messages":[
		 {"role":"user","content":"hi"},
		 {"role":"assistant","content":[{"type":"thinking","thinking":"x"},{"type":"text","text":"calling"},{"type":"tool_use","id":"t1","name":"calc"}]},
		 {"role":"user","content":[
		   {"type":"tool_result","tool_use_id":"t1","content":[{"type":"text","text":"4"},{"type":"text","text":"!"}],"is_error":true},
		   {"type":"text","text":"thanks"},
		   {"type":"image","source":{"type":"base64","media_type":"image/png","data":"YWJj"}},
		   {"type":"image","source":{"type":"url","url":"http://x/y.png"}}
		 ]}]}`)

	if len(out.System) != 2 || out.MaxTokens != 9 || out.Stop[0] != "S" {
		t.Errorf("header fields: %+v", out)
	}
	// ===============================
	// the tool_result leaves its user turn and becomes a tool-role message
	// placed before the rest of that turn, since the model must see the
	// result before the user's follow-up text
	if len(out.Messages) != 4 {
		t.Fatalf("messages = %+v", out.Messages)
	}
	asst := out.Messages[1].Content
	if len(asst) != 2 || asst[1].Kind != core.PartToolCall || asst[1].ToolArgs != "{}" {
		t.Errorf("assistant = %+v (thinking dropped, empty input becomes {})", asst)
	}
	res := out.Messages[2]
	if res.Role != core.RoleTool || res.Content[0].ToolResult != "4\n!" || !res.Content[0].ToolIsError {
		t.Errorf("tool result = %+v", res)
	}
	user := out.Messages[3].Content
	if len(user) != 3 || string(user[1].Data) != "abc" || user[2].URL != "http://x/y.png" {
		t.Errorf("user = %+v", user)
	}
}

func TestToCoreSystemAsString(t *testing.T) {
	out := decodeReq(t, `{"model":"m","max_tokens":1,"system":"be brief","messages":[{"role":"user","content":"x"}]}`)
	if len(out.System) != 1 || out.System[0].Text != "be brief" {
		t.Errorf("system = %+v", out.System)
	}
}

func TestThinkingBudgetToEffort(t *testing.T) {
	cases := map[string]string{
		`{"type":"enabled","budget_tokens":20000}`:  "high",
		`{"type":"enabled","budget_tokens":8000}`:   "medium",
		`{"type":"enabled","budget_tokens":2000}`:   "low",
		`{"type":"disabled","budget_tokens":20000}`: "",
	}
	for th, want := range cases {
		out := decodeReq(t, `{"model":"m","max_tokens":1,"thinking":`+th+`,"messages":[{"role":"user","content":"x"}]}`)
		if out.ReasoningEffort != want {
			t.Errorf("%s: effort = %q, want %q", th, out.ReasoningEffort, want)
		}
	}
}

func TestDecodeToolChoice(t *testing.T) {
	cases := map[string]core.ToolChoice{
		`{"type":"auto"}`:               {Mode: "auto"},
		`{"type":"any"}`:                {Mode: "required"},
		`{"type":"none"}`:               {Mode: "none"},
		`{"type":"tool","name":"calc"}`: {Mode: "tool", Name: "calc"},
		`{"type":"unheard-of"}`:         {},
		`null`:                          {},
		``:                              {},
	}
	for in, want := range cases {
		got, err := decodeToolChoice(json.RawMessage(in))
		if err != nil || got != want {
			t.Errorf("%q: got %+v err=%v, want %+v", in, got, err, want)
		}
	}
	if _, err := decodeToolChoice(json.RawMessage(`"auto"`)); err == nil {
		t.Error("a bare string tool_choice should be rejected")
	}
}

func TestToolResultText(t *testing.T) {
	cases := map[string]string{
		``:                             "",
		`null`:                         "",
		`"plain"`:                      "plain",
		`[{"type":"text","text":"a"}]`: "a",
		`{"odd":true}`:                 `{"odd":true}`, // neither string nor blocks: kept verbatim
	}
	for in, want := range cases {
		if got, _ := toolResultText(json.RawMessage(in)); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestDecodeRejectsBadShapes(t *testing.T) {
	if _, err := decodeSystem(json.RawMessage(`42`)); err == nil {
		t.Error("numeric system should be rejected")
	}
	if _, err := decodeBlocks(json.RawMessage(`42`)); err == nil {
		t.Error("numeric content should be rejected")
	}
}

func TestStopReasonMapping(t *testing.T) {
	cases := map[core.StopReason]string{
		core.StopEnd: "end_turn", core.StopToolUse: "tool_use", core.StopLength: "max_tokens", core.StopFiltered: "refusal",
	}
	for in, want := range cases {
		if got := stopReason(in); got != want {
			t.Errorf("stopReason(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestProviderSeesTranslatedRequest(t *testing.T) {
	p := &scripted.Provider{Events: []core.Event{{Kind: core.EventDone}}}
	post(t, newServer(t, p), `{"model":"claude-x","max_tokens":33,"temperature":0.5,"messages":[{"role":"user","content":"hi"}]}`)
	got := p.Last()
	if got == nil || got.Model != "echo" || got.MaxTokens != 33 || got.Temperature == nil || *got.Temperature != 0.5 {
		t.Errorf("request = %+v", got)
	}
}
