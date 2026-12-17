// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/anthropic/request_test.go
// Purpose       : Exercises the canonical-request to Messages-body translation
// =============================================================================

package anthropic

import (
	// ===============================
	// standard library
	"encoding/json"
	"testing"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/core"
)

// =============================================================================
//  helpers - small constructors so each test reads as the case it checks
// =============================================================================

func userMsg(parts ...core.Part) core.Message {
	return core.Message{Role: core.RoleUser, Content: parts}
}

func asstMsg(parts ...core.Part) core.Message {
	return core.Message{Role: core.RoleAssistant, Content: parts}
}

// toMap round-trips the body through JSON, so assertions are on what actually
// goes over the wire rather than on Go field names
func toMap(t *testing.T, v any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// =============================================================================
//  TestBuildRequestOAuthPreambleComesFirst
// =============================================================================

func TestBuildRequestOAuthPreambleComesFirst(t *testing.T) {
	req := &core.Request{
		System:   []core.Part{core.TextPart("be terse"), core.TextPart("   ")},
		Messages: []core.Message{userMsg(core.TextPart("hi"))},
	}

	// ===============================
	// with a subscription token the preamble is mandatory and goes first; the
	// blank system part is dropped
	out, err := buildRequest(req, "claude-x", true, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.System) != 2 || out.System[0].Text != claudeCodePreamble || out.System[1].Text != "be terse" {
		t.Fatalf("system = %+v", out.System)
	}

	// ===============================
	// an API key needs no preamble, and must not get one
	out, _ = buildRequest(req, "claude-x", false, 100)
	if len(out.System) != 1 || out.System[0].Text != "be terse" {
		t.Fatalf("api-key system = %+v", out.System)
	}
}

// =============================================================================
//  TestBuildRequestLimits - max_tokens default, streaming on, stop sequences
// =============================================================================

func TestBuildRequestLimits(t *testing.T) {
	temp := 0.3
	req := &core.Request{
		Messages:    []core.Message{userMsg(core.TextPart("hi"))},
		Temperature: &temp,
		Stop:        []string{"END"},
	}
	out, err := buildRequest(req, "m", false, 777)
	if err != nil {
		t.Fatal(err)
	}
	if out.MaxTokens != 777 || !out.Stream || out.Model != "m" {
		t.Fatalf("out = %+v", out)
	}
	if out.Temperature == nil || *out.Temperature != 0.3 || len(out.StopSeq) != 1 {
		t.Fatalf("sampling lost: %+v", out)
	}

	// ===============================
	// an explicit bound from the caller wins over the default
	req.MaxTokens = 50
	out, _ = buildRequest(req, "m", false, 777)
	if out.MaxTokens != 50 {
		t.Fatalf("MaxTokens = %d", out.MaxTokens)
	}
}

// =============================================================================
//  TestBuildRequestEmptyConversationIsRejected
// =============================================================================

func TestBuildRequestEmptyConversationIsRejected(t *testing.T) {
	// ===============================
	// messages that convert to nothing (empty text, thinking only) leave the
	// API nothing to answer, so the caller gets a 400 instead of its 400
	req := &core.Request{Messages: []core.Message{
		userMsg(core.TextPart("")),
		asstMsg(core.Part{Kind: core.PartThinking, Text: "hmm"}),
	}}
	_, err := buildRequest(req, "m", false, 10)
	if ce := core.AsError(err); err == nil || ce.Status != 400 || ce.Code != "empty_input" {
		t.Fatalf("err = %v", err)
	}
}

// =============================================================================
//  TestBuildRequestMergesAndPrepends - roles alternate and open on the user
// =============================================================================

func TestBuildRequestMergesAndPrepends(t *testing.T) {
	req := &core.Request{Messages: []core.Message{
		asstMsg(core.TextPart("earlier reply")),
		userMsg(core.TextPart("one")),
		userMsg(core.TextPart("two")),
	}}
	out, err := buildRequest(req, "m", false, 10)
	if err != nil {
		t.Fatal(err)
	}

	// ===============================
	// the assistant-first conversation gains a user opener, and the two
	// adjacent user turns fold into one
	if len(out.Messages) != 3 {
		t.Fatalf("messages = %+v", out.Messages)
	}
	roles := []string{out.Messages[0].Role, out.Messages[1].Role, out.Messages[2].Role}
	if roles[0] != "user" || roles[1] != "assistant" || roles[2] != "user" {
		t.Fatalf("roles = %v", roles)
	}
	if len(out.Messages[2].Content) != 2 {
		t.Fatalf("merged content = %+v", out.Messages[2].Content)
	}
}

func TestMergeAdjacentDoesNotMutateInput(t *testing.T) {
	in := []message{
		{Role: "user", Content: []block{{Type: "text", Text: "a"}}},
		{Role: "user", Content: []block{{Type: "text", Text: "b"}}},
	}
	_ = mergeAdjacent(in)
	if len(in) != 2 || len(in[0].Content) != 1 {
		t.Fatalf("input was modified: %+v", in)
	}
}

// =============================================================================
//  TestConvertMessageParts - every part kind lands as the right block
// =============================================================================

func TestConvertMessageParts(t *testing.T) {
	m, ok := convertMessage(core.Message{Role: core.RoleAssistant, Content: []core.Part{
		core.TextPart("calling"),
		{Kind: core.PartToolCall, ToolCallID: "c1", ToolName: "calc"}, // no args
		{Kind: core.PartThinking, Text: "dropped"},
	}})
	if !ok || m.Role != "assistant" || len(m.Content) != 2 {
		t.Fatalf("m = %+v ok=%v", m, ok)
	}

	// ===============================
	// a call with no arguments must still carry a valid JSON object
	if got := string(m.Content[1].Input); got != "{}" || m.Content[1].Type != "tool_use" {
		t.Fatalf("tool_use = %+v", m.Content[1])
	}

	// ===============================
	// tool results travel on the user side, tied to the call by id
	tr, ok := convertMessage(core.Message{Role: core.RoleTool, Content: []core.Part{
		{Kind: core.PartToolResult, ToolCallID: "c1", ToolResult: "4", ToolIsError: true},
	}})
	if !ok || tr.Role != "user" || tr.Content[0].Type != "tool_result" ||
		tr.Content[0].ToolUseID != "c1" || !tr.Content[0].IsError {
		t.Fatalf("tool result = %+v", tr)
	}
}

func TestConvertMessageImages(t *testing.T) {
	// ===============================
	// inline bytes are base64'd, defaulting the media type, and win over a URL
	m, _ := convertMessage(userMsg(core.Part{Kind: core.PartImage, Data: []byte("abc"), URL: "http://ignored"}))
	src := m.Content[0].Source
	if src.Type != "base64" || src.MediaType != "image/png" || src.Data != "YWJj" {
		t.Fatalf("inline image = %+v", src)
	}

	// ===============================
	// a URL-only image is passed by reference
	m, _ = convertMessage(userMsg(core.Part{Kind: core.PartImage, URL: "http://x/y.png"}))
	if s := m.Content[0].Source; s.Type != "url" || s.URL != "http://x/y.png" {
		t.Fatalf("url image = %+v", s)
	}

	// ===============================
	// an image with neither is skipped, leaving the turn unusable
	if _, ok := convertMessage(userMsg(core.Part{Kind: core.PartImage})); ok {
		t.Fatal("empty image should not produce a message")
	}
}

// =============================================================================
//  TestBuildRequestTools - schema defaulting and tool_choice vocabulary
// =============================================================================

func TestBuildRequestTools(t *testing.T) {
	cases := []struct {
		choice core.ToolChoice
		want   map[string]any // nil means the field is omitted
	}{
		{core.ToolChoice{}, nil},
		{core.ToolChoice{Mode: "auto"}, map[string]any{"type": "auto"}},
		{core.ToolChoice{Mode: "none"}, map[string]any{"type": "none"}},
		// "required" is spelled "any" on this API
		{core.ToolChoice{Mode: "required"}, map[string]any{"type": "any"}},
		{core.ToolChoice{Mode: "tool", Name: "calc"}, map[string]any{"type": "tool", "name": "calc"}},
	}
	for _, c := range cases {
		req := &core.Request{
			Messages:   []core.Message{userMsg(core.TextPart("hi"))},
			Tools:      []core.Tool{{Name: "calc"}, {Name: "web", Schema: json.RawMessage(`{"type":"object","properties":{"q":{"type":"string"}}}`)}},
			ToolChoice: c.choice,
		}
		out, err := buildRequest(req, "m", false, 10)
		if err != nil {
			t.Fatal(err)
		}
		m := toMap(t, out)

		tools := m["tools"].([]any)
		// ===============================
		// the schema-less tool gets the empty object schema, not null
		empty := tools[0].(map[string]any)["input_schema"].(map[string]any)
		if empty["type"] != "object" {
			t.Fatalf("empty schema = %v", empty)
		}
		if tools[1].(map[string]any)["input_schema"].(map[string]any)["properties"] == nil {
			t.Fatal("explicit schema was lost")
		}

		got, present := m["tool_choice"]
		if c.want == nil {
			if present {
				t.Fatalf("tool_choice should be omitted, got %v", got)
			}
			continue
		}
		gm := got.(map[string]any)
		for k, v := range c.want {
			if gm[k] != v {
				t.Fatalf("choice %+v: got %v, want %v", c.choice, gm, c.want)
			}
		}
	}
}

// =============================================================================
//  TestThinkingBudget - effort words, clamping and the floor
// =============================================================================

func TestThinkingBudget(t *testing.T) {
	cases := []struct {
		effort string
		max    int
		want   int
	}{
		{"", 8192, 0},
		{"bogus", 8192, 0},
		{"low", 8192, 4096},
		{" MEDIUM ", 20000, 10000},
		{"high", 64000, 24000},
		{"max", 64000, 24000},
		// budget must stay strictly below max_tokens, leaving 1024 for the reply
		{"high", 8192, 8192 - 1024},
		// and when that leaves less than the API's floor, thinking is dropped
		{"low", 2000, 0},
	}
	for _, c := range cases {
		if got := thinkingBudget(c.effort, c.max); got != c.want {
			t.Errorf("thinkingBudget(%q, %d) = %d, want %d", c.effort, c.max, got, c.want)
		}
	}
}

func TestBuildRequestThinkingClearsSampling(t *testing.T) {
	temp, topP := 0.2, 0.9
	req := &core.Request{
		Messages:        []core.Message{userMsg(core.TextPart("hi"))},
		Temperature:     &temp,
		TopP:            &topP,
		ReasoningEffort: "medium",
		MaxTokens:       20000,
	}
	out, err := buildRequest(req, "m", false, 10)
	if err != nil {
		t.Fatal(err)
	}

	// ===============================
	// extended thinking rejects custom sampling, so both are cleared
	if out.Thinking == nil || out.Thinking.BudgetTokens != 10000 || out.Thinking.Type != "enabled" {
		t.Fatalf("thinking = %+v", out.Thinking)
	}
	if out.Temperature != nil || out.TopP != nil {
		t.Fatal("temperature and top_p must be cleared when thinking is on")
	}
}
