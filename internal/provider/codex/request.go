// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/codex/request.go
// Purpose       : Translates a canonical request into a Responses-API payload
// =============================================================================

package codex

import (
	// ===============================
	// standard library
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/core"
)

// =============================================================================
//  emptySchema - the stand-in for a tool that takes no arguments
// =============================================================================

// emptySchema is what we send for a tool that declares no parameters; the
// backend rejects a missing or null schema.
var emptySchema = json.RawMessage(`{"type":"object","properties":{},"required":[]}`)

// =============================================================================
//  buildRequest - canonical request in, Responses body out
// =============================================================================

// buildRequest translates the canonical request into the Responses payload.
func buildRequest(req *core.Request, upstreamModel string, baseInstructions string) (*responsesRequest, error) {
	// ================================================
	// the fixed frame
	// ================================================

	// ===============================
	// streaming is not optional here: the adapter reads SSE even when the
	// caller wanted a single response, and collects it for them
	out := &responsesRequest{
		Model:             upstreamModel,
		Stream:            true, // we always stream upstream and collect if needed
		Store:             false,
		ParallelToolCalls: true,
		MaxOutputTokens:   req.MaxTokens,
		Temperature:       req.Temperature,
		TopP:              req.TopP,
	}

	// ================================================
	// instructions
	// ================================================

	// ===============================
	// System content becomes `instructions`. The Codex backend expects the
	// harness preamble first; anything the caller supplied is appended so that
	// their instructions win on conflict by being closer to the turn.
	var instr []string
	if baseInstructions != "" {
		instr = append(instr, baseInstructions)
	}
	if s := partsText(req.System); s != "" {
		instr = append(instr, s)
	}

	// ===============================
	// a blank line between the two halves so the model reads them as separate
	// blocks rather than one run-on paragraph
	out.Instructions = strings.Join(instr, "\n\n")

	// ================================================
	// conversation
	// ================================================

	// ===============================
	// one canonical message can expand to several items, so the results are
	// appended rather than assigned by index
	for _, m := range req.Messages {
		items, err := messageToItems(m)
		if err != nil {
			return nil, err
		}
		out.Input = append(out.Input, items...)
	}

	// ===============================
	// the backend answers an empty input array with an opaque 400, so catching
	// it here gives the caller a message they can act on
	if len(out.Input) == 0 {
		return nil, core.Errorf(400, "empty_input", "request contains no messages")
	}

	// ================================================
	// tools
	// ================================================

	// ===============================
	// a caller may legitimately declare a tool with no arguments, and the
	// backend refuses null, so the placeholder object schema goes in instead
	for _, t := range req.Tools {
		schema := json.RawMessage(t.Schema)
		if len(schema) == 0 || string(schema) == "null" {
			schema = emptySchema
		}
		out.Tools = append(out.Tools, responseTool{
			Type:        "function",
			Name:        t.Name,
			Description: t.Description,
			Parameters:  schema,
		})
	}

	// ===============================
	// the three mode words go through unchanged; naming a specific tool needs
	// the object form, and an unrecognised mode is dropped so the backend gets
	// to apply its own default
	switch req.ToolChoice.Mode {
	case "none", "auto", "required":
		out.ToolChoice = req.ToolChoice.Mode
	case "tool":
		out.ToolChoice = map[string]string{"type": "function", "name": req.ToolChoice.Name}
	}

	// ================================================
	// reasoning
	// ================================================

	// ===============================
	// only ask for reasoning when the caller named an effort we recognise:
	// sending the block to a model without a reasoning stage is an error, and
	// "auto" summaries are what surface the thinking deltas on the stream
	if effort := normaliseEffort(req.ReasoningEffort); effort != "" {
		out.Reasoning = &reasoningOpts{Effort: effort, Summary: "auto"}
	}

	return out, nil
}

// =============================================================================
//  normaliseEffort - maps the caller's wording onto the four accepted levels
// =============================================================================

// The backend rejects any other value outright, so an unknown word returns the
// empty string and the reasoning block is left off entirely.
func normaliseEffort(e string) string {
	// ===============================
	// the aliases exist because callers arrive from several vendor dialects
	// and each spells the same intent differently
	switch strings.ToLower(strings.TrimSpace(e)) {
	case "minimal", "none":
		return "minimal"
	case "low":
		return "low"
	case "medium", "default":
		return "medium"
	case "high", "max":
		return "high"
	}
	return ""
}

// =============================================================================
//  partsText - the text of a part list, with everything else discarded
// =============================================================================

// This is used for the system prompt, where only text has a meaning: an image
// in a system message has nowhere to go in the Responses shape.
func partsText(parts []core.Part) string {
	// ===============================
	// empty text parts are skipped so the join below cannot produce a stray
	// pair of blank lines
	var b []string
	for _, p := range parts {
		if p.Kind == core.PartText && p.Text != "" {
			b = append(b, p.Text)
		}
	}
	return strings.Join(b, "\n\n")
}

// =============================================================================
//  messageToItems - one canonical message, flattened into input items
// =============================================================================

// messageToItems flattens one canonical message. A single assistant message
// carrying both text and tool calls becomes several input items, which is how
// the Responses API represents that turn.
func messageToItems(m core.Message) ([]inputItem, error) {
	// ================================================
	// tool results
	// ================================================

	// ===============================
	// Tool results are their own item type and carry no role.
	if m.Role == core.RoleTool {
		var items []inputItem
		for _, p := range m.Content {
			if p.Kind != core.PartToolResult {
				continue
			}
			items = append(items, inputItem{
				Type:   "function_call_output",
				CallID: p.ToolCallID,
				Output: p.ToolResult,
			})
		}

		// ===============================
		// a tool message with nothing in it would leave the preceding call
		// unanswered, which the backend rejects further down the line
		if len(items) == 0 {
			return nil, core.Errorf(400, "bad_tool_message", "tool message has no tool_result content")
		}
		return items, nil
	}

	// ================================================
	// ordinary messages
	// ================================================

	// ===============================
	// the Responses API encodes direction in the part type, so replayed
	// assistant text has to be marked output_text or the backend refuses it
	textType := "input_text"
	if m.Role == core.RoleAssistant {
		textType = "output_text"
	}

	// ===============================
	// content stays inside the message item; extra collects the items that
	// have to sit beside it at the top level of the input array
	var content []contentPart
	var extra []inputItem

	for _, p := range m.Content {
		switch p.Kind {

		// ===============================
		// empty text is dropped rather than sent as a blank part, which the
		// backend treats as malformed
		case core.PartText:
			if p.Text != "" {
				content = append(content, contentPart{Type: textType, Text: p.Text})
			}

		// ===============================
		// Reasoning is not replayable across turns without its opaque
		// signature, so we drop it rather than send something the backend
		// will reject.
		case core.PartThinking:

		// ===============================
		// the backend only takes a URL, so raw bytes are inlined as a data:
		// URI; PNG is the safe assumption when the caller gave no media type
		case core.PartImage:
			url := p.URL
			if url == "" && len(p.Data) > 0 {
				mt := p.MediaType
				if mt == "" {
					mt = "image/png"
				}
				url = fmt.Sprintf("data:%s;base64,%s", mt, base64.StdEncoding.EncodeToString(p.Data))
			}

			// ===============================
			// an image with neither a URL nor bytes carries nothing, and
			// sending an empty image_url would fail the whole turn
			if url == "" {
				continue
			}
			content = append(content, contentPart{Type: "input_image", ImageURL: url})

		// ===============================
		// arguments must be valid JSON on the wire, so a call recorded with
		// none becomes an empty object rather than an empty string
		case core.PartToolCall:
			args := p.ToolArgs
			if strings.TrimSpace(args) == "" {
				args = "{}"
			}
			extra = append(extra, inputItem{
				Type:      "function_call",
				Name:      p.ToolName,
				Arguments: args,
				CallID:    p.ToolCallID,
			})

		// ===============================
		// a result attached to a non-tool message still has to become its own
		// top-level item, because that is the only place the API accepts one
		case core.PartToolResult:
			extra = append(extra, inputItem{
				Type:   "function_call_output",
				CallID: p.ToolCallID,
				Output: p.ToolResult,
			})
		}
	}

	// ================================================
	// assemble
	// ================================================

	// ===============================
	// a message item is only emitted when it has content; an assistant turn
	// that was purely a tool call has none, and an empty content array is
	// rejected upstream
	var items []inputItem
	if len(content) > 0 {
		items = append(items, inputItem{
			Type:    "message",
			Role:    string(m.Role),
			Content: content,
		})
	}

	// ===============================
	// calls and results follow the text they belong to, which is the order the
	// backend replays the turn in
	items = append(items, extra...)
	return items, nil
}
