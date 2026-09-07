// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/codex/models.go
// Purpose       : The model catalogue this adapter advertises to its clients
// =============================================================================

package codex

import (
	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/core"
)

// =============================================================================
//  defaultModels - the hand-maintained catalogue, overridable from config
// =============================================================================

// defaultModels is the catalogue this adapter advertises. The Codex backend
// does not expose a listing endpoint for subscription credentials, so the set
// is declared here and can be overridden in config when OpenAI ships or
// retires a model.
//
// The context and output figures are OpenAI's published numbers for these
// models; the subscription backend may enforce lower limits of its own, so
// treat them as advertised ceilings rather than guarantees.
var defaultModels = []core.Model{
	// ===============================
	// the coding-tuned variant, and the reason a Codex subscription is worth
	// proxying at all
	{
		ID:           "gpt-5-codex",
		Family:       "gpt-5",
		ContextLen:   272000,
		MaxOutput:    128000,
		Capabilities: []string{"tools", "reasoning", "vision"},
	},

	// ===============================
	// the general model, offered so a caller is not forced into the coding
	// tuning for ordinary work
	{
		ID:           "gpt-5",
		Family:       "gpt-5",
		ContextLen:   272000,
		MaxOutput:    128000,
		Capabilities: []string{"tools", "reasoning", "vision"},
	},

	// ===============================
	// the cheap tier, which is what a caller reaches for on high-volume or
	// latency-sensitive work
	{
		ID:           "gpt-5-mini",
		Family:       "gpt-5",
		ContextLen:   272000,
		MaxOutput:    128000,
		Capabilities: []string{"tools", "reasoning", "vision"},
	},

	// ===============================
	// the previous generation, kept for callers pinned to it; no vision, which
	// is why its capability list is shorter
	{
		ID:           "codex-mini-latest",
		Family:       "codex",
		ContextLen:   200000,
		MaxOutput:    100000,
		Capabilities: []string{"tools", "reasoning"},
	},
}
