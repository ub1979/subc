// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/core/model.go
// Purpose       : Describes a model the server is willing to serve
// =============================================================================

package core

// ===============================
// standard library
import "time"

// =============================================================================
//  Model - one entry in the catalogue the server advertises
// =============================================================================

// Model describes something the server is willing to serve.
type Model struct {
	// ================================================
	// ID is the caller-facing name; Provider and UpstreamID are the routing
	// half, kept apart so the public catalogue can be renamed without
	// touching what is actually dialled upstream
	ID         string `json:"id"`
	Provider   string `json:"provider"`
	UpstreamID string `json:"upstream_id"`

	// ================================================
	// advertised limits, so a surface can reject an impossible request before
	// spending an upstream call on it
	Family     string `json:"family,omitempty"`
	ContextLen int    `json:"context_length,omitempty"`
	MaxOutput  int    `json:"max_output_tokens,omitempty"`

	// ================================================
	// capabilities are free-form strings rather than flags so a new provider
	// feature can be advertised without a change to this struct
	Capabilities []string  `json:"capabilities,omitempty"` // "tools", "vision", "reasoning"
	Modified     time.Time `json:"modified,omitempty"`
}

// =============================================================================
//  Model.Supports - whether this model advertises a named capability
// =============================================================================

// Supports reports whether cap is among the model's advertised capabilities.
func (m Model) Supports(cap string) bool {
	// ================================================
	// the list is a handful of entries, so a linear scan beats the cost of
	// carrying a set alongside it
	for _, c := range m.Capabilities {
		// ===============================
		// an exact match is required: capability names are a fixed vocabulary,
		// not free text to be matched loosely
		if c == cap {
			return true
		}
	}

	// ===============================
	// nothing matched, so the caller must assume the feature is unavailable
	return false
}
