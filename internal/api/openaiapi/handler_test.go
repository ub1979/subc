// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/openaiapi/handler_test.go
// Purpose       : Exercises the OpenAI surface both ways with a scripted provider
// =============================================================================

package openaiapi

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

// newServer mounts the handler over a registry holding only the scripted
// provider, returning the server and the provider to inspect afterwards
func newServer(t *testing.T, p *scripted.Provider) *httptest.Server {
	t.Helper()
	reg := provider.NewRegistry()
	reg.Register(p)
	reg.Alias("gpt-4o", "scripted/echo")
	mux := http.NewServeMux()
	(&Handler{Registry: reg}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// call posts a body and returns status and response text
func call(t *testing.T, srv *httptest.Server, method, path, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// textTurn is the events of a plain text answer
func textTurn(text string) []core.Event {
	return []core.Event{
		{Kind: core.EventTextDelta, Text: text},
		{Kind: core.EventDone, StopReason: core.StopEnd, Usage: core.Usage{InputTokens: 3, OutputTokens: 2, CachedInputTokens: 1, ReasoningTokens: 1}},
	}
}

// toolTurn is the events of a turn that ends in one tool call
func toolTurn() []core.Event {
	return []core.Event{
		{Kind: core.EventToolCallStart, Index: 0, ToolCallID: "call_1", ToolName: "calc"},
		{Kind: core.EventToolCallDelta, Index: 0, ArgsDelta: `{"e":`},
		{Kind: core.EventToolCallDelta, Index: 0, ArgsDelta: `"2+2"}`},
		{Kind: core.EventToolCallEnd, Index: 0},
		{Kind: core.EventDone, StopReason: core.StopToolUse},
	}
}

// =============================================================================
//  Blocking responses
// =============================================================================

func TestBlockingTextResponse(t *testing.T) {
	p := &scripted.Provider{Events: textTurn("Hello")}
	srv := newServer(t, p)

	status, body := call(t, srv, "POST", "/v1/chat/completions", `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`)
	if status != 200 {
		t.Fatalf("status %d: %s", status, body)
	}
	var out struct {
		Object  string `json:"object"`
		Model   string `json:"model"`
		Choices []struct {
			Message      map[string]any `json:"message"`
			FinishReason string         `json:"finish_reason"`
		} `json:"choices"`
		Usage map[string]any `json:"usage"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}

	// ===============================
	// the caller sees the name it asked for, not the upstream's
	if out.Object != "chat.completion" || out.Model != "gpt-4o" {
		t.Errorf("object=%q model=%q", out.Object, out.Model)
	}
	if out.Choices[0].Message["content"] != "Hello" || out.Choices[0].FinishReason != "stop" {
		t.Errorf("choice = %+v", out.Choices[0])
	}
	if out.Usage["total_tokens"] != float64(5) || out.Usage["prompt_tokens_details"] == nil || out.Usage["completion_tokens_details"] == nil {
		t.Errorf("usage = %v", out.Usage)
	}

	// ===============================
	// and the provider was addressed by its own model name
	if got := p.Last().Model; got != "echo" {
		t.Errorf("upstream model = %q", got)
	}
}

func TestBlockingToolCallResponse(t *testing.T) {
	srv := newServer(t, &scripted.Provider{Events: toolTurn()})
	_, body := call(t, srv, "POST", "/v1/chat/completions", `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`)

	var out struct {
		Choices []struct {
			Message struct {
				Content   any `json:"content"`
				ToolCalls []struct {
					ID       string `json:"id"`
					Function struct{ Name, Arguments string }
				} `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	c := out.Choices[0]
	// ===============================
	// no text with a tool call means content is null, as OpenAI clients expect
	if c.Message.Content != nil || c.FinishReason != "tool_calls" {
		t.Errorf("content=%v finish=%q", c.Message.Content, c.FinishReason)
	}
	tc := c.Message.ToolCalls[0]
	if tc.ID != "call_1" || tc.Function.Name != "calc" || tc.Function.Arguments != `{"e":"2+2"}` {
		t.Errorf("tool call = %+v", tc)
	}
}

// =============================================================================
//  Streaming responses
// =============================================================================

// sseData extracts the data payloads of a stream body, in order
func sseData(body string) []string {
	var out []string
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "data: ") {
			out = append(out, strings.TrimPrefix(line, "data: "))
		}
	}
	return out
}

func TestStreamTextEndsWithFinishAndDone(t *testing.T) {
	srv := newServer(t, &scripted.Provider{Events: textTurn("Hi")})
	_, body := call(t, srv, "POST", "/v1/chat/completions",
		`{"model":"gpt-4o","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"hi"}]}`)
	data := sseData(body)

	// role chunk, content chunk, finish chunk, usage chunk, [DONE]
	if len(data) != 5 || data[len(data)-1] != "[DONE]" {
		t.Fatalf("frames = %q", data)
	}
	var first, content, finish, usage map[string]any
	json.Unmarshal([]byte(data[0]), &first)
	json.Unmarshal([]byte(data[1]), &content)
	json.Unmarshal([]byte(data[2]), &finish)
	json.Unmarshal([]byte(data[3]), &usage)

	delta := func(m map[string]any) map[string]any {
		return m["choices"].([]any)[0].(map[string]any)["delta"].(map[string]any)
	}
	if delta(first)["role"] != "assistant" || delta(content)["content"] != "Hi" {
		t.Errorf("first=%v content=%v", first, content)
	}
	if finish["choices"].([]any)[0].(map[string]any)["finish_reason"] != "stop" {
		t.Errorf("finish = %v", finish)
	}
	// ===============================
	// the usage chunk has an empty choices array, which is how clients tell it
	// from content
	if len(usage["choices"].([]any)) != 0 || usage["usage"] == nil {
		t.Errorf("usage chunk = %v", usage)
	}
}

func TestStreamOmitsUsageUnlessAsked(t *testing.T) {
	srv := newServer(t, &scripted.Provider{Events: textTurn("Hi")})
	_, body := call(t, srv, "POST", "/v1/chat/completions", `{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if strings.Contains(body, `"usage"`) {
		t.Errorf("usage sent without include_usage: %s", body)
	}
}

func TestStreamToolCallChunks(t *testing.T) {
	srv := newServer(t, &scripted.Provider{Events: toolTurn()})
	_, body := call(t, srv, "POST", "/v1/chat/completions", `{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`)

	var args strings.Builder
	var sawID, sawFinish bool
	for _, d := range sseData(body) {
		var m struct {
			Choices []struct {
				Delta struct {
					ToolCalls []struct {
						ID       string `json:"id"`
						Function struct{ Name, Arguments string }
					} `json:"tool_calls"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
		}
		if json.Unmarshal([]byte(d), &m) != nil || len(m.Choices) == 0 {
			continue
		}
		for _, tc := range m.Choices[0].Delta.ToolCalls {
			args.WriteString(tc.Function.Arguments)
			if tc.ID == "call_1" && tc.Function.Name == "calc" {
				sawID = true
			}
		}
		if m.Choices[0].FinishReason != nil && *m.Choices[0].FinishReason == "tool_calls" {
			sawFinish = true
		}
	}
	// ===============================
	// the argument fragments must concatenate back to the original JSON
	if args.String() != `{"e":"2+2"}` || !sawID || !sawFinish {
		t.Errorf("args=%q sawID=%v sawFinish=%v\n%s", args.String(), sawID, sawFinish, body)
	}
}

func TestStreamErrorIsReportedInBand(t *testing.T) {
	srv := newServer(t, &scripted.Provider{Events: []core.Event{
		{Kind: core.EventTextDelta, Text: "par"},
		{Kind: core.EventError, Err: core.Errorf(502, "boom", "upstream died")},
	}})
	status, body := call(t, srv, "POST", "/v1/chat/completions", `{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	// ===============================
	// headers are already sent as 200, so the failure travels as a data frame
	// followed by [DONE] rather than as a status code
	if status != 200 || !strings.Contains(body, "upstream died") || !strings.HasSuffix(strings.TrimSpace(body), "[DONE]") {
		t.Errorf("status=%d body=%s", status, body)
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
		code   string
	}{
		{"malformed body", &scripted.Provider{}, `{not json`, 400, "invalid_request_error", "invalid_request_error"},
		{"unknown model", &scripted.Provider{}, `{"model":"nope","messages":[{"role":"user","content":"x"}]}`, 404, "", ""},
		{"bad role", &scripted.Provider{}, `{"model":"gpt-4o","messages":[{"role":"wizard","content":"x"}]}`, 400, "invalid_request_error", "invalid_role"},
		{"n above one", &scripted.Provider{}, `{"model":"gpt-4o","n":2,"messages":[{"role":"user","content":"x"}]}`, 400, "invalid_request_error", "unsupported_parameter"},
		{"rate limited", &scripted.Provider{Err: &core.Error{Status: 429, Code: "slow", Message: "slow down"}},
			`{"model":"gpt-4o","messages":[{"role":"user","content":"x"}]}`, 429, "rate_limit_error", "slow"},
		{"auth failure", &scripted.Provider{Err: core.Errorf(401, "no_cred", "sign in")},
			`{"model":"gpt-4o","messages":[{"role":"user","content":"x"}]}`, 401, "authentication_error", "no_cred"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			status, body := call(t, newServer(t, c.prov), "POST", "/v1/chat/completions", c.body)
			if status != c.status {
				t.Fatalf("status = %d, want %d: %s", status, c.status, body)
			}
			var out struct {
				Error map[string]any `json:"error"`
			}
			if err := json.Unmarshal([]byte(body), &out); err != nil || out.Error == nil || out.Error["message"] == "" {
				t.Fatalf("body is not an OpenAI error: %s", body)
			}
			if c.typ != "" && out.Error["type"] != c.typ {
				t.Errorf("type = %v, want %q", out.Error["type"], c.typ)
			}
			if c.code != "" && out.Error["code"] != c.code {
				t.Errorf("code = %v, want %q", out.Error["code"], c.code)
			}
		})
	}
}

// =============================================================================
//  Request translation - toCore
// =============================================================================

func decodeReq(t *testing.T, js string) *core.Request {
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

func TestToCoreRolesAndContent(t *testing.T) {
	out := decodeReq(t, `{"model":"m","max_tokens":10,"max_completion_tokens":20,"stop":"X","messages":[
		{"role":"system","content":"sys"},
		{"role":"developer","content":[{"type":"text","text":"dev"}]},
		{"role":"user","content":[{"type":"text","text":"look"},{"type":"image_url","image_url":{"url":"data:image/jpeg;base64,YWJj"}},{"type":"image_url","image_url":{"url":"http://x/y.png"}}]},
		{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"calc","arguments":"{}"}}]},
		{"role":"tool","tool_call_id":"c1","content":[{"type":"text","text":"4"}]},
		{"role":"assistant","content":""}
	]}`)

	// ===============================
	// the newer limit field wins over the legacy one
	if out.MaxTokens != 20 || len(out.Stop) != 1 {
		t.Errorf("max=%d stop=%v", out.MaxTokens, out.Stop)
	}
	// ===============================
	// system and developer messages are hoisted out of the conversation
	if len(out.System) != 2 {
		t.Errorf("system = %+v", out.System)
	}
	// ===============================
	// the trailing empty assistant turn is dropped
	if len(out.Messages) != 3 {
		t.Fatalf("messages = %+v", out.Messages)
	}
	img := out.Messages[0].Content
	if len(img) != 3 || img[1].MediaType != "image/jpeg" || string(img[1].Data) != "abc" || img[2].URL != "http://x/y.png" {
		t.Errorf("user parts = %+v", img)
	}
	call := out.Messages[1].Content[0]
	if call.Kind != core.PartToolCall || call.ToolCallID != "c1" || call.ToolName != "calc" {
		t.Errorf("assistant part = %+v", call)
	}
	res := out.Messages[2]
	if res.Role != core.RoleTool || res.Content[0].ToolResult != "4" || res.Content[0].ToolCallID != "c1" {
		t.Errorf("tool message = %+v", res)
	}
}

func TestToCoreToolsAndChoice(t *testing.T) {
	out := decodeReq(t, `{"model":"m","messages":[{"role":"user","content":"x"}],
		"tools":[{"type":"function","function":{"name":"a","parameters":{"type":"object"}}},{"type":"retrieval"}],
		"functions":[{"name":"legacy"}],
		"tool_choice":{"type":"function","function":{"name":"a"}}}`)
	// ===============================
	// non-function tools are skipped; legacy functions are appended
	if len(out.Tools) != 2 || out.Tools[0].Name != "a" || out.Tools[1].Name != "legacy" {
		t.Errorf("tools = %+v", out.Tools)
	}
	if out.ToolChoice.Mode != "tool" || out.ToolChoice.Name != "a" {
		t.Errorf("choice = %+v", out.ToolChoice)
	}
}

func TestParseToolChoice(t *testing.T) {
	ok := map[string]string{`"auto"`: "auto", `"none"`: "none", `"required"`: "required", ``: ""}
	for in, want := range ok {
		got, err := parseToolChoice(json.RawMessage(in))
		if err != nil || got.Mode != want {
			t.Errorf("%s: got %+v err=%v", in, got, err)
		}
	}
	for _, bad := range []string{`"sometimes"`, `{"type":"function"}`, `42`} {
		if _, err := parseToolChoice(json.RawMessage(bad)); err == nil {
			t.Errorf("%s should be rejected", bad)
		}
	}
}

func TestParseStop(t *testing.T) {
	if got := parseStop([]any{"a", "", 3, "b"}); len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Errorf("array: %v", got)
	}
	if parseStop("") != nil || parseStop(nil) != nil || parseStop(5.0) != nil {
		t.Error("empty or non-string stop should be nil")
	}
}

func TestImagePartEdgeCases(t *testing.T) {
	// ===============================
	// a data URL that is not base64 is passed along untouched for upstream to
	// judge, whereas a base64 one that does not decode is the caller's error
	if p, err := imagePart("data:text/plain,hello"); err != nil || p.URL == "" {
		t.Errorf("non-base64 data URL: %+v %v", p, err)
	}
	if _, err := imagePart("data:image/png;base64,!!!"); err == nil {
		t.Error("invalid base64 should fail")
	}
	if _, err := imagePart("data:image/png;base64"); err == nil {
		t.Error("data URL without a comma should fail")
	}
}

func TestDecodeContentRejectsWrongType(t *testing.T) {
	if _, err := decodeContent(json.RawMessage(`42`)); err == nil {
		t.Fatal("numeric content should be rejected")
	}
}

func TestFinishReason(t *testing.T) {
	cases := map[core.StopReason]string{
		core.StopEnd: "stop", core.StopToolUse: "tool_calls", core.StopLength: "length", core.StopFiltered: "content_filter",
	}
	for in, want := range cases {
		if got := finishReason(in); got != want {
			t.Errorf("finishReason(%q) = %q, want %q", in, got, want)
		}
	}
}

// =============================================================================
//  Models
// =============================================================================

func TestListAndGetModels(t *testing.T) {
	srv := newServer(t, &scripted.Provider{})

	_, body := call(t, srv, "GET", "/v1/models", "")
	var list struct {
		Object string `json:"object"`
		Data   []struct {
			ID string `json:"id"`
		}
	}
	if err := json.Unmarshal([]byte(body), &list); err != nil || list.Object != "list" {
		t.Fatalf("list: %s", body)
	}
	// ===============================
	// each model is listed bare and prefixed, so either form resolves
	ids := map[string]bool{}
	for _, m := range list.Data {
		ids[m.ID] = true
	}
	if !ids["echo"] || !ids["scripted/echo"] {
		t.Errorf("ids = %v", ids)
	}

	status, body := call(t, srv, "GET", "/v1/models/scripted/echo", "")
	if status != 200 || !strings.Contains(body, `"owned_by":"scripted"`) {
		t.Errorf("get: %d %s", status, body)
	}
	if status, _ := call(t, srv, "GET", "/v1/models/nope", ""); status != 404 {
		t.Errorf("unknown model status = %d", status)
	}
}

// =============================================================================
//  Error body mapping
// =============================================================================

func TestErrorBodyTypes(t *testing.T) {
	cases := map[int]string{401: "authentication_error", 403: "authentication_error", 429: "rate_limit_error", 500: "api_error", 400: "invalid_request_error"}
	for status, want := range cases {
		if got := errorBody(&core.Error{Status: status})["type"]; got != want {
			t.Errorf("status %d: type = %v, want %q", status, got, want)
		}
	}
	// ===============================
	// an explicit type from upstream is never overridden by the status guess
	if got := errorBody(&core.Error{Status: 429, Type: "custom"})["type"]; got != "custom" {
		t.Errorf("type = %v", got)
	}
}
