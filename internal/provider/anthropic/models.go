package anthropic

import "github.com/idrak/subc/internal/core"

// defaultModels is the advertised catalogue. Anthropic does expose a listing
// endpoint, but it is not reachable with a subscription OAuth token, so the
// set is declared here and overridable in config.
var defaultModels = []core.Model{
	{ID: "claude-sonnet-4-5", Family: "claude-4-5", ContextLen: 200000, MaxOutput: 64000,
		Capabilities: []string{"tools", "vision", "reasoning"}},
	{ID: "claude-opus-4-1", Family: "claude-4-1", ContextLen: 200000, MaxOutput: 32000,
		Capabilities: []string{"tools", "vision", "reasoning"}},
	{ID: "claude-haiku-4-5", Family: "claude-4-5", ContextLen: 200000, MaxOutput: 64000,
		Capabilities: []string{"tools", "vision"}},
}
