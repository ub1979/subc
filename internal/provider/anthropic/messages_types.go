// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/anthropic/messages_types.go
// Purpose       : The wire shape of a Messages API request body
// =============================================================================

package anthropic

import (
	// ===============================
	// standard library
	"encoding/json"
)

// =============================================================================
//  messagesRequest - the JSON body posted to /v1/messages
// =============================================================================

type messagesRequest struct {
	// ================================================
	// the upstream model id, which is not always the id this server advertises
	Model string `json:"model"`

	// ================================================
	// system prompting is a list of blocks here rather than one string, which
	// is what makes the Claude Code preamble expressible as its own block
	System []systemBlock `json:"system,omitempty"`

	// ================================================
	// the conversation proper; the API requires it to be non-empty
	Messages []message `json:"messages"`

	// ================================================
	// declared tools, omitted entirely when the caller offered none
	Tools []tool `json:"tools,omitempty"`

	// ================================================
	// left untyped because the API accepts several unrelated object shapes here
	ToolChoice any `json:"tool_choice,omitempty"`

	// ================================================
	// never omitted: the API rejects a request that does not bound its output
	MaxTokens int `json:"max_tokens"`

	// ================================================
	// pointers so that "not set" is distinguishable from a deliberate zero
	Temperature *float64 `json:"temperature,omitempty"`
	TopP        *float64 `json:"top_p,omitempty"`

	// ================================================
	// caller-supplied strings that cut generation short
	StopSeq []string `json:"stop_sequences,omitempty"`

	// ================================================
	// always true; this adapter only ever consumes the event stream
	Stream bool `json:"stream"`

	// ================================================
	// present only when extended thinking was asked for, because sending it
	// disabled is not the same as leaving it out
	Thinking *thinkingConfig `json:"thinking,omitempty"`
}

// =============================================================================
//  thinkingConfig - the extended-thinking switch and the budget it works to
// =============================================================================

type thinkingConfig struct {
	// ================================================
	// the only value this adapter sends is "enabled"
	Type string `json:"type"`

	// ================================================
	// how much of max_tokens the model may spend reasoning before answering
	BudgetTokens int `json:"budget_tokens"`
}

// =============================================================================
//  systemBlock - one element of the system prompt list
// =============================================================================

type systemBlock struct {
	// ================================================
	// only text blocks are used; the field exists because the API tags every
	// block with its kind
	Type string `json:"type"`
	Text string `json:"text"`
}

// =============================================================================
//  message - one turn of the conversation
// =============================================================================

type message struct {
	// ================================================
	// "user" or "assistant"; this API has no separate tool or system role
	Role string `json:"role"`

	// ================================================
	// always the block form, even for a plain string of text, so that merging
	// two adjacent turns is a matter of concatenating slices
	Content []block `json:"content"`
}

// =============================================================================
//  block - one piece of a turn, discriminated by Type
// =============================================================================

type block struct {
	// ================================================
	// selects which of the groups below is meaningful for this block
	Type string `json:"type"`

	// ================================================
	// text
	Text string `json:"text,omitempty"`

	// tool_use
	ID    string          `json:"id,omitempty"`
	Name  string          `json:"name,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`

	// tool_result
	ToolUseID string `json:"tool_use_id,omitempty"`
	Content   string `json:"content,omitempty"`
	IsError   bool   `json:"is_error,omitempty"`

	// image
	Source *imageSource `json:"source,omitempty"`
}

// =============================================================================
//  imageSource - where the bytes of an image block come from
// =============================================================================

type imageSource struct {
	// ================================================
	// inline bytes and a fetched URL are alternatives, never both
	Type      string `json:"type"` // "base64" | "url"
	MediaType string `json:"media_type,omitempty"`
	Data      string `json:"data,omitempty"`
	URL       string `json:"url,omitempty"`
}

// =============================================================================
//  tool - one tool offered to the model
// =============================================================================

type tool struct {
	// ================================================
	// the name the model calls back with, which is how a result is matched up
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`

	// ================================================
	// passed through verbatim rather than re-encoded, so a caller's schema
	// reaches the model exactly as written
	InputSchema json.RawMessage `json:"input_schema"`
}
