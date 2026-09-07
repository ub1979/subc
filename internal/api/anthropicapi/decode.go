// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/anthropicapi/decode.go
// Purpose       : Conversion between the Messages wire terms and the core's
// =============================================================================

package anthropicapi

import (
	// ===============================
	// standard library
	"encoding/base64"
	"encoding/json"
	"strings"

	// ===============================
	// own packages
	"github.com/idrak/subc/internal/core"
)

// =============================================================================
//  messagesRequest.toCore - restates the client's request canonically
// =============================================================================

func (r *messagesRequest) toCore() (*core.Request, error) {
	// ===============================
	// everything here has the same meaning on both sides of the translation,
	// including max_tokens, which this format requires rather than defaults
	out := &core.Request{
		Model:       r.Model,
		Stream:      r.Stream,
		MaxTokens:   r.MaxTokens,
		Temperature: r.Temperature,
		TopP:        r.TopP,
		Stop:        r.StopSeq,
	}

	// ===============================
	// the system prompt lives outside the turn list in both formats, so it
	// only has to be reshaped, not moved
	sys, err := decodeSystem(r.System)
	if err != nil {
		return nil, err
	}
	out.System = sys

	// ================================================
	// extended thinking, expressed as an effort level
	// ================================================

	// ===============================
	// the core speaks in effort levels because not every provider takes a
	// token budget, so the requested budget is bucketed into one of three
	if r.Thinking != nil && r.Thinking.Type == "enabled" {
		switch {
		case r.Thinking.BudgetTokens >= 16000:
			out.ReasoningEffort = "high"
		case r.Thinking.BudgetTokens >= 8000:
			out.ReasoningEffort = "medium"
		default:
			out.ReasoningEffort = "low"
		}
	}

	// ================================================
	// the conversation, one turn at a time
	// ================================================

	for _, m := range r.Messages {
		// ===============================
		// content is either a string or an array of typed blocks
		blocks, err := decodeBlocks(m.Content)
		if err != nil {
			return nil, err
		}

		// ===============================
		// this format has only two roles, so anything not assistant is user
		role := core.RoleUser
		if m.Role == "assistant" {
			role = core.RoleAssistant
		}

		// Tool results arrive as user-role blocks; split them onto their own
		// canonical tool message so providers that separate them can.
		var normal, results []core.Part
		for _, b := range blocks {
			if b.Kind == core.PartToolResult {
				results = append(results, b)
			} else {
				normal = append(normal, b)
			}
		}

		// ===============================
		// the results go first, because they answer the assistant turn that
		// came immediately before this one
		if len(results) > 0 {
			out.Messages = append(out.Messages, core.Message{Role: core.RoleTool, Content: results})
		}

		// ===============================
		// an empty half is dropped rather than sent, since providers reject a
		// turn with no content
		if len(normal) > 0 {
			out.Messages = append(out.Messages, core.Message{Role: role, Content: normal})
		}
	}

	// ===============================
	// tools map across one for one; the schema is carried through untouched
	for _, t := range r.Tools {
		out.Tools = append(out.Tools, core.Tool{
			Name:        t.Name,
			Description: t.Description,
			Schema:      t.InputSchema,
		})
	}

	// ===============================
	// tool_choice is translated rather than passed through, because this
	// format and the core disagree on what the modes are called
	tc, err := decodeToolChoice(r.ToolChoice)
	if err != nil {
		return nil, err
	}
	out.ToolChoice = tc

	// ===============================
	// hand the canonical request to the caller, who will resolve the model
	// name against the registry before using it
	return out, nil
}

// =============================================================================
//  decodeSystem - reads the string or block-array form of the system prompt
// =============================================================================

func decodeSystem(raw json.RawMessage) ([]core.Part, error) {
	// ===============================
	// an omitted field and an explicit null both mean there is no system
	// prompt, which is a normal request
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}

	// ===============================
	// the plain string form is the common case; an empty string is a prompt
	// the model cannot use, so it is dropped rather than sent on
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		if s == "" {
			return nil, nil
		}
		return []core.Part{core.TextPart(s)}, nil
	}

	// ===============================
	// anything that is neither a string nor an array of blocks is a client bug
	// worth naming, since the request would otherwise lose its instructions
	var blocks []inBlock
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return nil, core.Errorf(400, "invalid_request_error", "system must be a string or an array of text blocks")
	}

	// ===============================
	// only text is meaningful in a system prompt, and the cache-control
	// markers that ride along with it have no canonical counterpart
	var parts []core.Part
	for _, b := range blocks {
		if b.Text != "" {
			parts = append(parts, core.TextPart(b.Text))
		}
	}
	return parts, nil
}

// =============================================================================
//  decodeBlocks - turns one turn's content blocks into canonical parts
// =============================================================================

func decodeBlocks(raw json.RawMessage) ([]core.Part, error) {
	// ===============================
	// an omitted field and an explicit null both mean the turn carried no
	// content
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}

	// ===============================
	// the plain string form is the common case; an empty string carries
	// nothing worth sending upstream
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		if s == "" {
			return nil, nil
		}
		return []core.Part{core.TextPart(s)}, nil
	}

	// ===============================
	// anything that is neither a string nor an array of blocks is a client
	// bug worth naming, since the request would otherwise lose content
	var blocks []inBlock
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return nil, core.Errorf(400, "invalid_request_error", "message content must be a string or an array of blocks")
	}

	// ================================================
	// the array form, one typed block at a time
	// ================================================

	// ===============================
	// unknown block types fall out of the switch and are dropped, so that a
	// newer client feature does not fail the whole request
	var parts []core.Part
	for _, b := range blocks {
		switch b.Type {

		// ===============================
		// an empty text block carries nothing worth sending upstream
		case "text":
			if b.Text != "" {
				parts = append(parts, core.TextPart(b.Text))
			}

		case "thinking", "redacted_thinking":
			// Not replayable without its signature; dropped deliberately.

		// ===============================
		// what the model asked to call last turn, replayed so the provider
		// sees the same history the client does
		case "tool_use":
			// ===============================
			// the arguments are forwarded as a JSON string, and an absent
			// input has to become an empty object rather than the literal
			// "null", which providers reject
			args := string(b.Input)
			if args == "" || args == "null" {
				args = "{}"
			}
			parts = append(parts, core.Part{
				Kind:       core.PartToolCall,
				ToolCallID: b.ID,
				ToolName:   b.Name,
				ToolArgs:   args,
			})

		// ===============================
		// what the client's tool answered; the canonical form keeps a result
		// as a single string, so whatever shape arrived is flattened
		case "tool_result":
			text, err := toolResultText(b.Content)
			if err != nil {
				return nil, err
			}
			parts = append(parts, core.Part{
				Kind:        core.PartToolResult,
				ToolCallID:  b.ToolUseID,
				ToolResult:  text,
				ToolIsError: b.IsError,
			})

		// ===============================
		// an image, either linked or inlined
		case "image":
			// ===============================
			// a block with no source is an empty placeholder rather than an
			// error
			if b.Source == nil {
				continue
			}
			// ===============================
			// a real link is left as a link, so the provider fetches it rather
			// than this server proxying the image
			if b.Source.Type == "url" && b.Source.URL != "" {
				parts = append(parts, core.Part{Kind: core.PartImage, URL: b.Source.URL})
				continue
			}
			// ===============================
			// a payload that will not decode would reach the provider as
			// corrupt bytes, so it is caught here where the message can name
			// the cause
			data, err := base64.StdEncoding.DecodeString(b.Source.Data)
			if err != nil {
				return nil, core.Errorf(400, "invalid_request_error", "image source data is not valid base64")
			}
			// ===============================
			// the decoded form travels as bytes plus media type, which every
			// provider adapter can re-encode however it needs to
			parts = append(parts, core.Part{Kind: core.PartImage, MediaType: b.Source.MediaType, Data: data})
		}
	}

	// ===============================
	// the parts in the order the client wrote them, which is the order the
	// model will read them in
	return parts, nil
}

// =============================================================================
//  toolResultText - flattens a tool_result's content down to one string
// =============================================================================

// toolResultText flattens the several shapes a tool_result content may take.
func toolResultText(raw json.RawMessage) (string, error) {
	// ===============================
	// a tool that returned nothing is a normal outcome, not a failure
	if len(raw) == 0 || string(raw) == "null" {
		return "", nil
	}

	// ===============================
	// the plain string form is what most tools send back
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s, nil
	}

	// ===============================
	// the block-array form, which is how a tool returns text alongside other
	// content
	var blocks []inBlock
	if err := json.Unmarshal(raw, &blocks); err != nil {
		// An arbitrary JSON value is still a legitimate result; pass it
		// through verbatim rather than failing the request.
		return string(raw), nil
	}

	// ===============================
	// only text survives the flattening, since the canonical result is a
	// single string
	var out []string
	for _, b := range blocks {
		if b.Text != "" {
			out = append(out, b.Text)
		}
	}

	// ===============================
	// newlines keep separate blocks readable as separate lines to the model
	return strings.Join(out, "\n"), nil
}

// =============================================================================
//  decodeToolChoice - maps this format's tool_choice onto the core's modes
// =============================================================================

func decodeToolChoice(raw json.RawMessage) (core.ToolChoice, error) {
	// ===============================
	// an absent field leaves the decision to the provider's default
	if len(raw) == 0 || string(raw) == "null" {
		return core.ToolChoice{}, nil
	}

	// ===============================
	// this format has only the object form, and only these two keys of it
	// carry meaning the core can act on
	var obj struct {
		Type string `json:"type"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return core.ToolChoice{}, core.Errorf(400, "invalid_request_error", "tool_choice must be an object")
	}

	// ===============================
	// the names differ between the two vocabularies: "any" here is what the
	// core calls "required", meaning some tool must be called
	switch obj.Type {
	case "auto":
		return core.ToolChoice{Mode: "auto"}, nil
	case "any":
		return core.ToolChoice{Mode: "required"}, nil
	case "none":
		return core.ToolChoice{Mode: "none"}, nil
	case "tool":
		return core.ToolChoice{Mode: "tool", Name: obj.Name}, nil
	}

	// ===============================
	// an unrecognised type falls back to the provider's default rather than
	// failing a request that is otherwise valid
	return core.ToolChoice{}, nil
}

// =============================================================================
//  stopReason - names the canonical stop reason the way this format does
// =============================================================================

func stopReason(s core.StopReason) string {
	// ===============================
	// clients branch on this string, so each canonical reason has to land on
	// the exact spelling the format defines
	switch s {
	case core.StopToolUse:
		return "tool_use"
	case core.StopLength:
		return "max_tokens"
	case core.StopFiltered:
		return "refusal"
	// ===============================
	// a normal end of turn, and also the safest answer for a reason this
	// surface has no word for
	default:
		return "end_turn"
	}
}
