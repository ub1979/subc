// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/core/response.go
// Purpose       : Holds a fully assembled turn once the stream has been drained
// =============================================================================

package core

// =============================================================================
//  ToolCall - a completed tool call assembled from stream events
// =============================================================================

// ToolCall is a completed tool call assembled from stream events.
type ToolCall struct {
	// ================================================
	// Args stays a string because it is handed straight back to the caller,
	// who owns the schema; decoding it here would only risk losing fields
	ID   string `json:"id"`
	Name string `json:"name"`
	Args string `json:"args"` // raw JSON object
}

// =============================================================================
//  Response - a fully assembled non-streaming turn
// =============================================================================

// Response is a fully assembled non-streaming turn.
type Response struct {
	// ================================================
	// Model is what the upstream resolved to, which the caller needs in order
	// to know what actually answered them
	Model string `json:"model"`

	// ================================================
	// the two content channels are kept apart so a surface can forward the
	// answer without leaking reasoning it is not allowed to show
	Text     string `json:"text"`
	Thinking string `json:"thinking,omitempty"`

	// ================================================
	// tool calls are in the order the model announced them, because the
	// caller may depend on that order when executing them
	ToolCalls []ToolCall `json:"tool_calls,omitempty"`

	// ================================================
	// the verdict and the bill, both filled from the terminal event
	StopReason StopReason `json:"stop_reason"`
	Usage      Usage      `json:"usage"`
}
