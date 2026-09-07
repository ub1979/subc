// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/core/usage.go
// Purpose       : Token accounting reported back for a completed turn
// =============================================================================

package core

// =============================================================================
//  Usage - token counts for a turn, as far as the provider will tell us
// =============================================================================

// Usage is token accounting, best effort — not every provider reports it.
type Usage struct {
	// ================================================
	// a zero Usage is indistinguishable from "the provider said nothing", so
	// callers must treat these as a hint rather than a bill
	InputTokens       int `json:"input_tokens"`
	OutputTokens      int `json:"output_tokens"`
	CachedInputTokens int `json:"cached_input_tokens,omitempty"`
	ReasoningTokens   int `json:"reasoning_tokens,omitempty"`
}
