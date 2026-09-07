// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/codex/request_test.go
// Purpose       : Checks the canonical-to-Responses translation in request.go
// =============================================================================

package codex

import (
	// ===============================
	// standard library
	"testing"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/core"
)

// =============================================================================
//  TestBuildRequestShapesResponsesPayload - the wire body a turn produces
// =============================================================================

// The backend answers a malformed body with an opaque 400, so the shape is
// pinned here rather than discovered in production.
func TestBuildRequestShapesResponsesPayload(t *testing.T) {
	// ===============================
	// one request exercising every branch that has to survive translation:
	// system text, sampling knobs, reasoning, a tool call, its result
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

	// ===============================
	// the preamble has to come first so the caller's own instructions sit
	// closer to the turn and win on conflict
	if out.Instructions != "PREAMBLE\n\nbe terse" {
		t.Errorf("instructions = %q", out.Instructions)
	}

	// ===============================
	// streaming is how this adapter always reads upstream, and storing a
	// gateway user's turn in someone else's account would be a leak
	if !out.Stream || out.Store {
		t.Errorf("stream=%v store=%v; want stream on and store off", out.Stream, out.Store)
	}

	// ===============================
	// the effort word has to survive normalisation, or the model silently
	// thinks less than the caller asked for
	if out.Reasoning == nil || out.Reasoning.Effort != "high" {
		t.Errorf("reasoning = %+v", out.Reasoning)
	}

	// ===============================
	// user message, assistant message, function_call, function_call_output
	if len(out.Input) != 4 {
		t.Fatalf("got %d input items: %+v", len(out.Input), out.Input)
	}

	// ===============================
	// direction is encoded in the part type, so replayed assistant text must
	// be output_text; input_text there is rejected by the backend
	if out.Input[0].Content[0].Type != "input_text" {
		t.Errorf("user text type = %q, want input_text", out.Input[0].Content[0].Type)
	}
	if out.Input[1].Content[0].Type != "output_text" {
		t.Errorf("assistant text type = %q, want output_text", out.Input[1].Content[0].Type)
	}

	// ===============================
	// the call and its result are lifted out of their messages into top-level
	// items, which is the only place the Responses API accepts them
	if out.Input[2].Type != "function_call" || out.Input[2].CallID != "call_1" {
		t.Errorf("tool call item = %+v", out.Input[2])
	}
	if out.Input[3].Type != "function_call_output" || out.Input[3].Output != "4" {
		t.Errorf("tool result item = %+v", out.Input[3])
	}

	// ===============================
	// A tool with no schema must still send a valid object schema.
	if string(out.Tools[0].Parameters) != string(emptySchema) {
		t.Errorf("tool parameters = %s", out.Tools[0].Parameters)
	}
}
