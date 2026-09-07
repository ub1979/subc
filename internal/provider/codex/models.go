package codex

import "github.com/idrak/subc/internal/core"

// defaultModels is the catalogue this adapter advertises. The Codex backend
// does not expose a listing endpoint for subscription credentials, so the set
// is declared here and can be overridden in config when OpenAI ships or
// retires a model.
var defaultModels = []core.Model{
	{
		ID:           "gpt-5-codex",
		Family:       "gpt-5",
		ContextLen:   272000,
		MaxOutput:    128000,
		Capabilities: []string{"tools", "reasoning", "vision"},
	},
	{
		ID:           "gpt-5",
		Family:       "gpt-5",
		ContextLen:   272000,
		MaxOutput:    128000,
		Capabilities: []string{"tools", "reasoning", "vision"},
	},
	{
		ID:           "gpt-5-mini",
		Family:       "gpt-5",
		ContextLen:   272000,
		MaxOutput:    128000,
		Capabilities: []string{"tools", "reasoning", "vision"},
	},
	{
		ID:           "codex-mini-latest",
		Family:       "codex",
		ContextLen:   200000,
		MaxOutput:    100000,
		Capabilities: []string{"tools", "reasoning"},
	},
}
