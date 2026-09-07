// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/core/request.go
// Purpose       : The canonical inference request every API surface translates into
// =============================================================================

package core

// =============================================================================
//  Request - the canonical inference request
// =============================================================================

// Request is the canonical inference request.
type Request struct {
	// ================================================
	// Model is the caller-facing model name, e.g. "gpt-5-codex" or
	// "codex/gpt-5". Routing resolves this to a provider + upstream model.
	Model string `json:"model"`

	// ================================================
	// System holds system-level instructions, kept separate from Messages
	// because several providers require that separation.
	System []Part `json:"system,omitempty"`

	// ================================================
	// the conversation proper, in the order the model must read it
	Messages []Message `json:"messages"`

	// ================================================
	// what the model is allowed to call, and how firmly it is steered there
	Tools      []Tool     `json:"tools,omitempty"`
	ToolChoice ToolChoice `json:"tool_choice,omitempty"`

	// ================================================
	// sampling controls; the pointer fields distinguish "caller said 0" from
	// "caller said nothing", which providers treat very differently
	MaxTokens   int      `json:"max_tokens,omitempty"`
	Temperature *float64 `json:"temperature,omitempty"`
	TopP        *float64 `json:"top_p,omitempty"`
	Stop        []string `json:"stop,omitempty"`

	// ================================================
	// ReasoningEffort is "minimal" | "low" | "medium" | "high" where supported.
	ReasoningEffort string `json:"reasoning_effort,omitempty"`

	// ================================================
	// Stream reflects what the *client* asked for. Providers always stream
	// internally; this only decides how the API surface renders the result.
	Stream bool `json:"stream,omitempty"`

	// ================================================
	// Metadata carries surface-specific hints that must survive translation.
	Metadata map[string]string `json:"metadata,omitempty"`
}
