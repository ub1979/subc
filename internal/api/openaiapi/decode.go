// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/openaiapi/decode.go
// Purpose       : Conversion between the OpenAI wire terms and the core's
// =============================================================================

package openaiapi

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
//  chatRequest.toCore - restates the client's request in the canonical form
// =============================================================================

// toCore translates the inbound request into the canonical form.
func (r *chatRequest) toCore() (*core.Request, error) {
	// ===============================
	// several completions would mean fanning one upstream stream into n
	// choices, which neither the core nor the SSE writer has a shape for, so
	// refuse it up front rather than silently returning one
	if r.N > 1 {
		return nil, core.Errorf(400, "unsupported_parameter",
			"n > 1 is not supported: this server streams a single completion per request")
	}

	// ================================================
	// the fields that carry across unchanged
	// ================================================

	// ===============================
	// everything here has the same meaning on both sides of the translation
	out := &core.Request{
		Model:           r.Model,
		Stream:          r.Stream,
		Temperature:     r.Temperature,
		TopP:            r.TopP,
		ReasoningEffort: r.ReasoningEffort,
		MaxTokens:       r.MaxCompletionTokens,
	}

	// ===============================
	// max_completion_tokens is the current name for max_tokens, so fall back
	// to the older field only when the client did not send the newer one
	if out.MaxTokens == 0 {
		out.MaxTokens = r.MaxTokens
	}

	// ===============================
	// stop is one of two JSON shapes, which parseStop reduces to a list
	out.Stop = parseStop(r.Stop)

	// ================================================
	// the conversation, one turn at a time
	// ================================================

	// ===============================
	// each inbound role lands in a different place in the canonical request:
	// system prompts are hoisted out of the message list entirely, and tool
	// results become their own message
	for _, m := range r.Messages {
		switch m.Role {

		// ===============================
		// "developer" is the newer spelling of "system"; both feed the one
		// system slot the core keeps outside the turn list
		case "system", "developer":
			parts, err := decodeContent(m.Content)
			if err != nil {
				return nil, err
			}
			out.System = append(out.System, parts...)

		// ===============================
		// a user turn is content only, in either the string or the array form
		case "user":
			parts, err := decodeContent(m.Content)
			if err != nil {
				return nil, err
			}
			out.Messages = append(out.Messages, core.Message{Role: core.RoleUser, Content: parts})

		// ===============================
		// an assistant turn replays what the model said last time, which is
		// its text plus any tool calls it made
		case "assistant":
			parts, err := decodeContent(m.Content)
			if err != nil {
				return nil, err
			}
			// ===============================
			// the tool calls sit beside the content in the wire format but are
			// ordinary parts in the canonical one
			for _, tc := range m.ToolCalls {
				parts = append(parts, core.Part{
					Kind:       core.PartToolCall,
					ToolCallID: tc.ID,
					ToolName:   tc.Function.Name,
					ToolArgs:   tc.Function.Arguments,
				})
			}
			// ===============================
			// an assistant turn with nothing in it carries no history, and
			// providers reject empty turns, so drop it
			if len(parts) == 0 {
				continue
			}
			out.Messages = append(out.Messages, core.Message{Role: core.RoleAssistant, Content: parts})

		// ===============================
		// "function" is the legacy name for a tool result; the canonical form
		// keeps a result as a single string, so flatten whatever shape arrived
		case "tool", "function":
			text, err := contentAsText(m.Content)
			if err != nil {
				return nil, err
			}
			out.Messages = append(out.Messages, core.Message{
				Role: core.RoleTool,
				Content: []core.Part{{
					Kind:       core.PartToolResult,
					ToolCallID: m.ToolCallID,
					ToolResult: text,
				}},
			})

		// ===============================
		// an unrecognised role would be dropped silently otherwise, which
		// looks to the caller like the model ignoring their instructions
		default:
			return nil, core.Errorf(400, "invalid_role", "unknown message role %q", m.Role)
		}
	}

	// ================================================
	// the tools the client is offering
	// ================================================

	// ===============================
	// the envelope names a type, and only a function has a canonical
	// representation here
	for _, t := range r.Tools {
		if t.Type != "" && t.Type != "function" {
			continue // only function tools have a canonical representation
		}
		out.Tools = append(out.Tools, core.Tool{
			Name:        t.Function.Name,
			Description: t.Function.Description,
			Schema:      t.Function.Parameters,
		})
	}

	// ===============================
	// the pre-tools spelling of the same thing, kept because SDKs pinned to
	// older versions still send it
	for _, f := range r.Functions { // legacy field, still emitted by older SDKs
		out.Tools = append(out.Tools, core.Tool{Name: f.Name, Description: f.Description, Schema: f.Parameters})
	}

	// ===============================
	// tool_choice is validated rather than passed through, because a typo
	// here changes whether the model may call a tool at all
	tc, err := parseToolChoice(r.ToolChoice)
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
//  parseStop - reduces the two accepted shapes of "stop" to a list
// =============================================================================

func parseStop(v any) []string {
	// ===============================
	// the field is typed any because the format accepts a single sequence or
	// an array of them, and an unknown shape is treated as "no stop"
	switch s := v.(type) {

	// ===============================
	// a lone sequence still means a list of one, and an empty string would
	// stop generation immediately, so it is not a stop sequence
	case string:
		if s != "" {
			return []string{s}
		}

	// ===============================
	// the array form arrives as []any because the field was decoded into an
	// interface, so each element has to be checked before it is kept
	case []any:
		var out []string
		for _, item := range s {
			if str, ok := item.(string); ok && str != "" {
				out = append(out, str)
			}
		}
		return out
	}

	// ===============================
	// nothing usable was sent, which is the common case
	return nil
}

// =============================================================================
//  parseToolChoice - reads the string or object form of tool_choice
// =============================================================================

func parseToolChoice(raw json.RawMessage) (core.ToolChoice, error) {
	// ===============================
	// an absent field leaves the decision to the provider's default
	if len(raw) == 0 {
		return core.ToolChoice{}, nil
	}

	// ================================================
	// the string form: a mode that applies to every tool
	// ================================================

	// ===============================
	// a successful string decode is what identifies the shape; the error is
	// the signal to fall through to the object form below
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		switch s {
		// ===============================
		// the three modes the format defines, passed through by name
		case "auto", "none", "required":
			return core.ToolChoice{Mode: s}, nil
		// ===============================
		// an unknown mode is refused rather than defaulted, because guessing
		// could let the model call a tool the client meant to forbid
		default:
			return core.ToolChoice{}, core.Errorf(400, "invalid_tool_choice", "unknown tool_choice %q", s)
		}
	}

	// ================================================
	// the object form: one named tool the model must call
	// ================================================

	// ===============================
	// only the function name matters here; the surrounding type field adds
	// nothing the canonical form can use
	var obj struct {
		Type     string `json:"type"`
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return core.ToolChoice{}, core.Errorf(400, "invalid_tool_choice", "tool_choice is neither a string nor an object")
	}

	// ===============================
	// without a name there is no tool to force, and forwarding an empty one
	// would make the provider fail with a far less obvious message
	if obj.Function.Name == "" {
		return core.ToolChoice{}, core.Errorf(400, "invalid_tool_choice", "tool_choice object is missing function.name")
	}

	// ===============================
	// the canonical form spells "call exactly this one" as mode plus name
	return core.ToolChoice{Mode: "tool", Name: obj.Function.Name}, nil
}

// =============================================================================
//  decodeContent - handles both the string and array forms of content
// =============================================================================

// decodeContent handles both the string and array forms of message content.
func decodeContent(raw json.RawMessage) ([]core.Part, error) {
	// ===============================
	// an omitted field and an explicit null both mean the turn carried no
	// content, which is legitimate for an assistant turn that only called
	// tools
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}

	// ===============================
	// the plain string form is the common case; an empty string is content
	// the model cannot use, so it is dropped rather than sent on
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		if s == "" {
			return nil, nil
		}
		return []core.Part{core.TextPart(s)}, nil
	}

	// ===============================
	// anything that is neither a string nor an array of parts is a client
	// bug worth naming, since the request would otherwise lose content
	var arr []contentPart
	if err := json.Unmarshal(raw, &arr); err != nil {
		return nil, core.Errorf(400, "invalid_content", "message content must be a string or an array of parts")
	}

	// ================================================
	// the array form, one typed part at a time
	// ================================================

	// ===============================
	// unknown part types fall out of the switch and are dropped, so that a
	// newer client feature does not fail the whole request
	var parts []core.Part
	for _, p := range arr {
		switch p.Type {

		// ===============================
		// the empty type is the older shorthand for text, and an empty string
		// carries nothing worth sending upstream
		case "text", "input_text", "":
			if p.Text != "" {
				parts = append(parts, core.TextPart(p.Text))
			}

		// ===============================
		// the two spellings of an image part; a part with no URL is an empty
		// placeholder rather than an error
		case "image_url", "input_image":
			if p.ImageURL == nil || p.ImageURL.URL == "" {
				continue
			}
			// ===============================
			// the URL may be a real link or an inlined data URL, which is the
			// distinction imagePart exists to make
			part, err := imagePart(p.ImageURL.URL)
			if err != nil {
				return nil, err
			}
			parts = append(parts, part)
		}
	}

	// ===============================
	// the parts in the order the client wrote them, which is the order the
	// model will read them in
	return parts, nil
}

// =============================================================================
//  imagePart - turns an image URL into either a link or inline bytes
// =============================================================================

func imagePart(url string) (core.Part, error) {
	// ===============================
	// an ordinary link is left as a link, so the provider fetches it rather
	// than this server proxying the image
	if !strings.HasPrefix(url, "data:") {
		return core.Part{Kind: core.PartImage, URL: url}, nil
	}

	// ===============================
	// a data URL is "data:<meta>,<payload>"; without the comma there is no
	// payload to decode
	meta, payload, ok := strings.Cut(strings.TrimPrefix(url, "data:"), ",")
	if !ok {
		return core.Part{}, core.Errorf(400, "invalid_image", "malformed data URL")
	}

	// ===============================
	// the media type is what the provider needs to know; the encoding decides
	// whether the payload can be decoded at all
	mediaType, encoding, _ := strings.Cut(meta, ";")
	if encoding != "base64" {
		// Passing it through unchanged is more useful than rejecting it, since
		// some providers accept the URL form directly.
		return core.Part{Kind: core.PartImage, URL: url}, nil
	}

	// ===============================
	// a payload that will not decode would reach the provider as corrupt
	// bytes, so it is caught here where the message can name the cause
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return core.Part{}, core.Errorf(400, "invalid_image", "data URL payload is not valid base64")
	}

	// ===============================
	// the decoded form travels as bytes plus media type, which every provider
	// adapter can re-encode however it needs to
	return core.Part{Kind: core.PartImage, MediaType: mediaType, Data: data}, nil
}

// =============================================================================
//  contentAsText - flattens message content down to a single string
// =============================================================================

func contentAsText(raw json.RawMessage) (string, error) {
	// ===============================
	// reuse the full decoder so the string and array forms behave identically
	// here and in a normal message
	parts, err := decodeContent(raw)
	if err != nil {
		return "", err
	}

	// ===============================
	// a tool result is a single string in the canonical form, so anything
	// that is not text (an image, say) has nowhere to go and is dropped
	var out []string
	for _, p := range parts {
		if p.Kind == core.PartText {
			out = append(out, p.Text)
		}
	}

	// ===============================
	// newlines keep separate parts readable as separate lines to the model
	return strings.Join(out, "\n"), nil
}

// =============================================================================
//  finishReason - names the canonical stop reason the way OpenAI clients do
// =============================================================================

func finishReason(s core.StopReason) string {
	// ===============================
	// clients branch on this string, so each canonical reason has to land on
	// the exact spelling the format defines
	switch s {
	case core.StopToolUse:
		return "tool_calls"
	case core.StopLength:
		return "length"
	case core.StopFiltered:
		return "content_filter"
	// ===============================
	// a normal end of turn, and also the safest answer for a reason this
	// surface has no word for
	default:
		return "stop"
	}
}
