// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/anthropic/models.go
// Purpose       : The catalogue of Claude models this provider advertises
// =============================================================================

package anthropic

import (
	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/core"
)

// =============================================================================
//  defaultModels - the catalogue served when the operator declares none
// =============================================================================

// defaultModels is the advertised catalogue. Anthropic does expose a listing
// endpoint, but it is not reachable with a subscription OAuth token, so the
// set is declared here and overridable in config.
var defaultModels = []core.Model{
	// ===============================
	// the general-purpose default, and the only one of the three that carries
	// the full output limit alongside reasoning
	{ID: "claude-sonnet-4-5", Family: "claude-4-5", ContextLen: 200000, MaxOutput: 64000,
		Capabilities: []string{"tools", "vision", "reasoning"}},

	// ===============================
	// the strongest model of the set, bounded to a smaller answer
	{ID: "claude-opus-4-1", Family: "claude-4-1", ContextLen: 200000, MaxOutput: 32000,
		Capabilities: []string{"tools", "vision", "reasoning"}},

	// ===============================
	// the cheap, fast option; it is listed without reasoning because extended
	// thinking is not something this model is offered for
	{ID: "claude-haiku-4-5", Family: "claude-4-5", ContextLen: 200000, MaxOutput: 64000,
		Capabilities: []string{"tools", "vision"}},
}
