// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/core/part.go
// Purpose       : Carries one piece of a message's content as a tagged union
// =============================================================================

package core

// =============================================================================
//  PartKind - the tag that says which payload of a Part is meaningful
// =============================================================================

// PartKind discriminates the union in Part.
type PartKind string

// =============================================================================
//  PartKind values - every content shape the vocabulary can carry
// =============================================================================

// ===============================
// a Part is a union rather than five separate types because providers hand
// content back interleaved in a single ordered list
const (
	PartText       PartKind = "text"
	PartImage      PartKind = "image"
	PartToolCall   PartKind = "tool_call"
	PartToolResult PartKind = "tool_result"
	PartThinking   PartKind = "thinking"
)

// =============================================================================
//  Part - one element of a message's content
// =============================================================================

// Part is one element of a message's content. Exactly one of the payload
// fields is meaningful, selected by Kind.
type Part struct {
	// ================================================
	// Kind is read first by every consumer; the fields below are only
	// trustworthy for the kinds named above them
	Kind PartKind `json:"kind"`

	// ================================================
	// PartText, PartThinking
	Text string `json:"text,omitempty"`

	// ================================================
	// PartImage. Data is raw bytes; MediaType is e.g. "image/png".
	// URL is used instead when the source is remote and the provider can fetch it.
	MediaType string `json:"media_type,omitempty"`
	Data      []byte `json:"data,omitempty"`
	URL       string `json:"url,omitempty"`

	// ================================================
	// PartToolCall
	ToolCallID string `json:"tool_call_id,omitempty"`
	ToolName   string `json:"tool_name,omitempty"`
	ToolArgs   string `json:"tool_args,omitempty"` // raw JSON object

	// ================================================
	// PartToolResult
	ToolResult  string `json:"tool_result,omitempty"`
	ToolIsError bool   `json:"tool_is_error,omitempty"`
}

// =============================================================================
//  TextPart - shorthand for the overwhelmingly common plain-text part
// =============================================================================

// TextPart wraps a plain string as a text Part.
func TextPart(s string) Part { return Part{Kind: PartText, Text: s} }
