// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/anthropic/request.go
// Purpose       : Building a Messages API request body from a canonical request
// =============================================================================

package anthropic

import (
	// ===============================
	// standard library
	"encoding/base64"
	"encoding/json"
	"strings"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/core"
)

// =============================================================================
//  claudeCodePreamble - the identity string the OAuth path is required to send
// =============================================================================

// claudeCodePreamble must be the first system block when authenticating with a
// Claude Code subscription token. The API rejects OAuth-authenticated requests
// that do not identify themselves this way.
const claudeCodePreamble = "You are Claude Code, Anthropic's official CLI for Claude."

// =============================================================================
//  emptySchema - what a tool declares when the caller gave it no schema
// =============================================================================

// ===============================
// the API requires input_schema on every tool, so a tool that takes no
// arguments still has to say so with an object schema that has no properties
var emptySchema = json.RawMessage(`{"type":"object","properties":{}}`)

// =============================================================================
//  buildRequest - maps a canonical request onto the Messages API wire body
// =============================================================================

func buildRequest(req *core.Request, upstreamModel string, oauth bool, defaultMaxTokens int) (*messagesRequest, error) {
	// ================================================
	// sampling and limits
	// ================================================

	// ===============================
	// streaming is not optional for this adapter: the pump is the only reader
	// of the response, and it reads events
	out := &messagesRequest{
		Model:       upstreamModel,
		Stream:      true,
		MaxTokens:   req.MaxTokens,
		Temperature: req.Temperature,
		TopP:        req.TopP,
		StopSeq:     req.Stop,
	}

	// ===============================
	// the API refuses a request with no output bound, so a caller who omitted
	// one gets this package's default rather than a rejection
	if out.MaxTokens <= 0 {
		out.MaxTokens = defaultMaxTokens
	}

	// ================================================
	// system prompt
	// ================================================

	// ===============================
	// this block has to come first, before anything the caller asked for; an
	// OAuth-authenticated request without it is rejected outright
	if oauth {
		out.System = append(out.System, systemBlock{Type: "text", Text: claudeCodePreamble})
	}

	// ===============================
	// only text carries into a system block, and a blank one would waste a
	// block without changing the prompt
	for _, p := range req.System {
		if p.Kind == core.PartText && strings.TrimSpace(p.Text) != "" {
			out.System = append(out.System, systemBlock{Type: "text", Text: p.Text})
		}
	}

	// ================================================
	// conversation
	// ================================================

	// ===============================
	// a turn that converted to nothing at all is dropped rather than sent as
	// an empty message, which the API would refuse
	for _, m := range req.Messages {
		msg, ok := convertMessage(m)
		if ok {
			out.Messages = append(out.Messages, msg)
		}
	}

	// ===============================
	// nothing survived conversion, which is the caller's fault and is worth
	// saying plainly instead of letting the API say it
	if len(out.Messages) == 0 {
		return nil, core.Errorf(400, "empty_input", "request contains no messages")
	}

	// The API requires alternating roles starting with user; merge adjacent
	// same-role messages rather than rejecting input other surfaces accept.
	out.Messages = mergeAdjacent(out.Messages)

	// ===============================
	// a conversation that opens on the assistant is legal elsewhere, so a
	// minimal user turn is prepended rather than the request being refused
	if out.Messages[0].Role != "user" {
		out.Messages = append([]message{{
			Role:    "user",
			Content: []block{{Type: "text", Text: "(continue)"}},
		}}, out.Messages...)
	}

	// ================================================
	// tools
	// ================================================

	// ===============================
	// a missing or null schema would be rejected, so it is replaced with the
	// no-argument object schema
	for _, t := range req.Tools {
		schema := json.RawMessage(t.Schema)
		if len(schema) == 0 || string(schema) == "null" {
			schema = emptySchema
		}
		out.Tools = append(out.Tools, tool{Name: t.Name, Description: t.Description, InputSchema: schema})
	}

	// ===============================
	// the canonical vocabulary and this API's differ on one word: "required"
	// here is spelled "any", meaning some tool but no particular one
	switch req.ToolChoice.Mode {
	case "auto":
		out.ToolChoice = map[string]string{"type": "auto"}
	case "none":
		out.ToolChoice = map[string]string{"type": "none"}
	case "required":
		out.ToolChoice = map[string]string{"type": "any"}
	case "tool":
		out.ToolChoice = map[string]string{"type": "tool", "name": req.ToolChoice.Name}
	}

	// ================================================
	// extended thinking
	// ================================================

	// Extended thinking needs a token budget strictly below max_tokens.
	if budget := thinkingBudget(req.ReasoningEffort, out.MaxTokens); budget > 0 {
		out.Thinking = &thinkingConfig{Type: "enabled", BudgetTokens: budget}

		// Thinking is incompatible with a temperature other than 1.
		// Clearing both fields lets the API apply its own required values
		// rather than refusing whatever the caller happened to ask for.
		out.Temperature = nil
		out.TopP = nil
	}

	return out, nil
}

// =============================================================================
//  thinkingBudget - how many tokens the requested effort level is worth
// =============================================================================

func thinkingBudget(effort string, maxTokens int) int {
	// ===============================
	// the effort word comes from a caller and is matched loosely; anything
	// unrecognised, including the empty string, means thinking was not asked
	// for at all
	var budget int
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "low":
		budget = 4096
	case "medium":
		budget = 10000
	case "high", "max":
		budget = 24000
	default:
		return 0
	}

	// ===============================
	// the budget has to leave room for an answer, so a budget that would meet
	// or exceed the output limit is pulled back to leave a visible reply
	if budget >= maxTokens {
		budget = maxTokens - 1024
	}

	// ===============================
	// below the API's floor there is no budget worth sending, so thinking is
	// dropped rather than the whole request being refused
	if budget < 1024 {
		return 0
	}
	return budget
}

// =============================================================================
//  convertMessage - one canonical turn as blocks, false if nothing survives
// =============================================================================

func convertMessage(m core.Message) (message, bool) {
	// ================================================
	// role
	// ================================================

	// ===============================
	// this API knows only two roles, so everything that is not the assistant
	// speaking is folded onto the user side
	role := "user"
	switch m.Role {
	case core.RoleAssistant:
		role = "assistant"
	case core.RoleTool, core.RoleUser:
		role = "user" // tool results are user-role blocks in this API
	case core.RoleSystem:
		// A system message reaching here was not hoisted into System; fold it
		// into the conversation rather than dropping it.
		role = "user"
	}

	// ================================================
	// content
	// ================================================

	var blocks []block
	for _, p := range m.Content {
		switch p.Kind {

		// ===============================
		// an empty string would cost a block without saying anything
		case core.PartText:
			if p.Text != "" {
				blocks = append(blocks, block{Type: "text", Text: p.Text})
			}

		case core.PartThinking:
			// Dropped: replaying thinking requires its cryptographic signature,
			// which the canonical form does not carry.

		// ===============================
		// inline bytes win over a URL when both are present, since they are
		// already in hand; an image with neither is skipped rather than sent
		// as an empty source the API would reject
		case core.PartImage:
			src := &imageSource{Type: "base64", MediaType: p.MediaType}
			if len(p.Data) > 0 {
				if src.MediaType == "" {
					src.MediaType = "image/png"
				}
				src.Data = base64.StdEncoding.EncodeToString(p.Data)
			} else if p.URL != "" {
				src = &imageSource{Type: "url", URL: p.URL}
			} else {
				continue
			}
			blocks = append(blocks, block{Type: "image", Source: src})

		// ===============================
		// the arguments are passed through as raw JSON, so a call with no
		// arguments still has to be a valid empty object
		case core.PartToolCall:
			args := p.ToolArgs
			if strings.TrimSpace(args) == "" {
				args = "{}"
			}
			blocks = append(blocks, block{
				Type:  "tool_use",
				ID:    p.ToolCallID,
				Name:  p.ToolName,
				Input: json.RawMessage(args),
			})

		// ===============================
		// the call id is what ties this result back to the tool_use block the
		// model emitted earlier in the conversation
		case core.PartToolResult:
			blocks = append(blocks, block{
				Type:      "tool_result",
				ToolUseID: p.ToolCallID,
				Content:   p.ToolResult,
				IsError:   p.ToolIsError,
			})
		}
	}

	// ===============================
	// a turn made entirely of parts this API cannot express is reported as
	// unusable, so the caller drops it instead of sending an empty message
	if len(blocks) == 0 {
		return message{}, false
	}
	return message{Role: role, Content: blocks}, true
}

// =============================================================================
//  mergeAdjacent - folds runs of same-role turns into one, preserving order
// =============================================================================

func mergeAdjacent(msgs []message) []message {
	// ===============================
	// a zero-capacity slice over the same array, so appending always allocates
	// fresh storage rather than writing over the input the caller still holds
	out := msgs[:0:0]

	// ===============================
	// a turn whose role repeats the previous one is appended to that turn's
	// blocks, which is what keeps roles strictly alternating
	for _, m := range msgs {
		if n := len(out); n > 0 && out[n-1].Role == m.Role {
			out[n-1].Content = append(out[n-1].Content, m.Content...)
			continue
		}
		out = append(out, m)
	}
	return out
}
