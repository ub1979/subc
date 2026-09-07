// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/openaiapi/request_types.go
// Purpose       : Wire structs for an inbound OpenAI chat completion body
// =============================================================================

package openaiapi

import (
	// ===============================
	// standard library
	"encoding/json"
)

// =============================================================================
//  chatRequest - one decoded POST /v1/chat/completions body
// =============================================================================

type chatRequest struct {
	// ================================================
	// the model name as the client spelled it, before the registry maps it
	// onto an upstream name, together with the conversation to continue
	Model    string        `json:"model"`
	Messages []chatMessage `json:"messages"`

	// ================================================
	// tools reach us under two spellings: Functions is the pre-tools field
	// that older SDKs still emit. ToolChoice stays raw because the format
	// allows either a bare string or an object.
	Tools      []chatTool      `json:"tools,omitempty"`
	Functions  []functionDef   `json:"functions,omitempty"` // legacy
	ToolChoice json.RawMessage `json:"tool_choice,omitempty"`

	// ================================================
	// streaming is opt-in, and the usage totals ride on an extra final chunk
	// that is only sent when the client asks for it
	Stream        bool `json:"stream,omitempty"`
	StreamOptions *struct {
		IncludeUsage bool `json:"include_usage"`
	} `json:"stream_options,omitempty"`

	// ================================================
	// sampling controls. The pointers keep "the client said nothing" distinct
	// from a deliberate zero, MaxCompletionTokens is the current spelling of
	// MaxTokens, and N is accepted only so the handler can refuse it.
	MaxTokens           int      `json:"max_tokens,omitempty"`
	MaxCompletionTokens int      `json:"max_completion_tokens,omitempty"`
	Temperature         *float64 `json:"temperature,omitempty"`
	TopP                *float64 `json:"top_p,omitempty"`
	Stop                any      `json:"stop,omitempty"`
	ReasoningEffort     string   `json:"reasoning_effort,omitempty"`
	User                string   `json:"user,omitempty"`
	N                   int      `json:"n,omitempty"`
}

// =============================================================================
//  chatMessage - one turn of the conversation as the client sent it
// =============================================================================

type chatMessage struct {
	// ================================================
	// Content is raw because the format allows a plain string or an array of
	// typed parts, and the two have to be told apart at decode time
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content,omitempty"`
	Name       string          `json:"name,omitempty"`
	ToolCalls  []toolCall      `json:"tool_calls,omitempty"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
}

// =============================================================================
//  toolCall - a tool invocation, in the shape the format uses both ways
// =============================================================================

type toolCall struct {
	// ================================================
	// Index is a pointer because it is absent on a replayed assistant turn and
	// present on a streamed delta, where zero is a real position
	Index    *int   `json:"index,omitempty"`
	ID       string `json:"id,omitempty"`
	Type     string `json:"type,omitempty"`
	Function struct {
		// ================================================
		// arguments travel as a JSON string, not as JSON, so that a stream can
		// hand them over in fragments
		Name      string `json:"name,omitempty"`
		Arguments string `json:"arguments,omitempty"`
	} `json:"function"`
}

// =============================================================================
//  chatTool - the tools[] envelope, which today only ever wraps a function
// =============================================================================

type chatTool struct {
	// ================================================
	// Type is carried so an unknown future kind can be recognised and skipped
	// rather than mistaken for a function
	Type     string      `json:"type"`
	Function functionDef `json:"function"`
}

// =============================================================================
//  functionDef - a callable the client is offering to the model
// =============================================================================

type functionDef struct {
	// ================================================
	// the schema is passed through untouched, since this server is not the
	// thing that validates the model's arguments against it
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

// =============================================================================
//  contentPart - one element of the array form of message content
// =============================================================================

// contentPart is one element of the array form of message content.
type contentPart struct {
	// ================================================
	// text and images arrive through the same array, distinguished only by
	// Type, so both payload fields are optional
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	ImageURL *struct {
		URL string `json:"url"`
	} `json:"image_url,omitempty"`
}
