// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/codex/responses_types.go
// Purpose       : The Responses-API request wire types this adapter emits
// =============================================================================

package codex

import (
	// ===============================
	// standard library
	"encoding/json"
)

// The Codex backend speaks the Responses API, not Chat Completions. These
// types cover the subset we emit.
//
// Nothing here is generated from a published schema: the field names were read
// off the Codex CLI's traffic, so an unexpected 400 from the backend is most
// likely a field on one of these structs that has been renamed upstream.

// =============================================================================
//  responsesRequest - the whole body of one POST to the Responses endpoint
// =============================================================================

type responsesRequest struct {
	// ================================================
	// the model id, sent exactly as the backend names it
	Model string `json:"model"`

	// ================================================
	// system-level guidance; the Responses API keeps this out of the input
	// array rather than modelling it as a message
	Instructions string `json:"instructions,omitempty"`

	// ================================================
	// the conversation itself, flattened into items rather than messages
	Input []inputItem `json:"input"`

	// ================================================
	// the function declarations offered for this turn
	Tools []responseTool `json:"tools,omitempty"`

	// ================================================
	// either a mode string or a {type,name} object, which is why it cannot be
	// typed more tightly than any
	ToolChoice any `json:"tool_choice,omitempty"`

	// ================================================
	// sent unconditionally: the backend's default has changed before, so
	// stating it keeps behaviour stable across their releases
	ParallelToolCalls bool `json:"parallel_tool_calls"`

	// ================================================
	// always true in practice — the adapter reads SSE even for a non-streaming
	// caller — but the field is explicit so the wire body is self-describing
	Stream bool `json:"stream"`

	// ================================================
	// server-side retention of the turn; kept off so a gateway user's traffic
	// is not persisted in someone else's account
	Store bool `json:"store"`

	// ================================================
	// reasoning effort and summary, omitted entirely for models that have no
	// reasoning stage
	Reasoning *reasoningOpts `json:"reasoning,omitempty"`

	// ================================================
	// opt-in extra payloads the backend will attach to events
	Include []string `json:"include,omitempty"`

	// ================================================
	// zero means "the backend decides", which is why these carry omitempty
	// and the sampling knobs below are pointers
	MaxOutputTokens int `json:"max_output_tokens,omitempty"`

	// ================================================
	// pointers so an unset temperature is left to the model's own default
	// rather than being pinned to 0
	Temperature *float64 `json:"temperature,omitempty"`
	TopP        *float64 `json:"top_p,omitempty"`
}

// =============================================================================
//  reasoningOpts - how hard the model should think, and whether we see it
// =============================================================================

type reasoningOpts struct {
	// ================================================
	// one of minimal / low / medium / high; the backend rejects anything else
	Effort string `json:"effort,omitempty"`

	// ================================================
	// asking for a summary is what makes reasoning deltas appear on the
	// stream at all; the raw chain of thought is never sent
	Summary string `json:"summary,omitempty"`
}

// =============================================================================
//  responseTool - one callable function as the Responses API declares it
// =============================================================================

type responseTool struct {
	// ================================================
	// the only value this adapter ever sends; the API has other tool kinds
	// (web search, file search) that a subscription gateway has no use for
	Type string `json:"type"` // "function"

	// ================================================
	// the name the model will call back with, matched against the caller's
	// tool list when the result comes home
	Name string `json:"name"`

	// ================================================
	// what the model reads to decide whether this tool fits
	Description string `json:"description,omitempty"`

	// ================================================
	// kept raw so the caller's JSON Schema reaches the backend byte for byte,
	// with no round trip through a Go type that might drop a keyword
	Parameters json.RawMessage `json:"parameters"`

	// ================================================
	// left false: strict mode rejects schemas the backend cannot compile, and
	// a caller's tool must not stop working because of that
	Strict bool `json:"strict"`
}

// =============================================================================
//  inputItem - one entry in the input array, whatever kind it happens to be
// =============================================================================

// inputItem is the union of everything that can appear in the input array.
type inputItem struct {
	// ================================================
	// the discriminator: message, function_call, or function_call_output.
	// Every field below is read only for the type that names it.
	Type string `json:"type"`

	// ================================================
	// type == "message"
	Role    string        `json:"role,omitempty"`
	Content []contentPart `json:"content,omitempty"`

	// ================================================
	// type == "function_call"
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
	CallID    string `json:"call_id,omitempty"`

	// ================================================
	// type == "function_call_output"
	Output string `json:"output,omitempty"`
}

// =============================================================================
//  contentPart - one piece of a message's content
// =============================================================================

type contentPart struct {
	// ================================================
	// the direction is encoded in the type, not in the enclosing role: text
	// the user sent is input_text, text the model produced is output_text
	Type string `json:"type"` // input_text | output_text | input_image

	// ================================================
	// set for the two text kinds
	Text string `json:"text,omitempty"`

	// ================================================
	// set for input_image, either a real URL or an inline data: URI
	ImageURL string `json:"image_url,omitempty"`
}
