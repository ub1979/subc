// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/core/tool.go
// Purpose       : Describes the tools a caller offers the model for a request
// =============================================================================

package core

// =============================================================================
//  Tool - a function the caller is offering to the model
// =============================================================================

// Tool is a function the caller is offering to the model.
type Tool struct {
	// ================================================
	// the name is what comes back on a tool call, so it is the join key
	// between the offer here and the model's answer
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`

	// ================================================
	// Schema is a raw JSON Schema object describing the parameters.
	// ===============================
	// kept as raw bytes because every provider re-serialises it in its own
	// envelope, and decoding it here would only risk losing fields
	Schema []byte `json:"schema,omitempty"`
}

// =============================================================================
//  ToolChoice - how hard the caller is pushing the model toward a tool
// =============================================================================

// ToolChoice constrains tool selection.
type ToolChoice struct {
	// ================================================
	// an empty Mode means the caller expressed no preference, which is not
	// the same as "auto" and must survive translation as an absence
	Mode string `json:"mode,omitempty"` // "", "auto", "none", "required", "tool"
	Name string `json:"name,omitempty"` // when Mode == "tool"
}
