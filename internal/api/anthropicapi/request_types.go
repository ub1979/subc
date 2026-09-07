// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/anthropicapi/request_types.go
// Purpose       : Wire structs for an inbound Anthropic messages body
// =============================================================================

package anthropicapi

import (
	// ===============================
	// standard library
	"encoding/json"
)

// =============================================================================
//  messagesRequest - one decoded POST /v1/messages body
// =============================================================================

type messagesRequest struct {
	// ================================================
	// System and ToolChoice stay raw because each has more than one accepted
	// JSON shape, and the two have to be told apart at decode time
	Model      string          `json:"model"`
	System     json.RawMessage `json:"system,omitempty"`
	Messages   []inMessage     `json:"messages"`
	Tools      []inTool        `json:"tools,omitempty"`
	ToolChoice json.RawMessage `json:"tool_choice,omitempty"`

	// ================================================
	// sampling controls. MaxTokens is required by this format rather than
	// optional, and the pointers keep "the client said nothing" distinct from
	// a deliberate zero.
	MaxTokens   int      `json:"max_tokens"`
	Temperature *float64 `json:"temperature,omitempty"`
	TopP        *float64 `json:"top_p,omitempty"`
	StopSeq     []string `json:"stop_sequences,omitempty"`
	Stream      bool     `json:"stream,omitempty"`

	// ================================================
	// extended thinking is requested here as a token budget, which the core
	// expresses as an effort level instead
	Thinking *struct {
		Type         string `json:"type"`
		BudgetTokens int    `json:"budget_tokens"`
	} `json:"thinking,omitempty"`
}

// =============================================================================
//  inMessage - one turn of the conversation as the client sent it
// =============================================================================

type inMessage struct {
	// ================================================
	// Content is raw because the format allows a plain string or an array of
	// typed blocks, and only this format's two roles ever appear here
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

// =============================================================================
//  inBlock - one content block, in the union of every block shape
// =============================================================================

type inBlock struct {
	// ================================================
	// Type selects which of the field groups below is meaningful; the rest
	// stay zero, which is why they are all optional
	Type string `json:"type"`

	// ================================================
	// text, and also the text carried inside a tool_result block
	Text string `json:"text,omitempty"`

	// ================================================
	// tool_use: Input is raw so that the model's arguments reach the provider
	// byte for byte
	ID    string          `json:"id,omitempty"`
	Name  string          `json:"name,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`

	// ================================================
	// tool_result: ToolUseID pairs this result with the call that asked for
	// it, and IsError tells the model the tool failed rather than returned
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Content   json.RawMessage `json:"content,omitempty"`
	IsError   bool            `json:"is_error,omitempty"`

	// ================================================
	// image: the source is either a link or inline base64, which the source's
	// own Type distinguishes
	Source *struct {
		Type      string `json:"type"`
		MediaType string `json:"media_type"`
		Data      string `json:"data"`
		URL       string `json:"url"`
	} `json:"source,omitempty"`
}

// =============================================================================
//  inTool - a callable the client is offering to the model
// =============================================================================

type inTool struct {
	// ================================================
	// the schema is passed through untouched, since this server is not the
	// thing that validates the model's arguments against it
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema,omitempty"`
}
