// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/config/provider.go
// Purpose       : The provider stanza of the config file, down to its models
// =============================================================================

package config

import (
	// ===============================
	// own packages
	"github.com/idrak/subc/internal/core"
)

// =============================================================================
//  Provider - one upstream as the config file describes it
// =============================================================================

// Provider is one configured upstream.
type Provider struct {
	// ================================================
	// Type selects the adapter: "codex", "anthropic", "subprocess", "mock".
	Type string `json:"type"`
	// Name overrides the routing prefix. Defaults to the adapter's own name.
	Name string `json:"name"`
	// Enabled defaults to true; set false to keep a stanza without loading it.
	Enabled *bool `json:"enabled"`

	// ================================================
	// BaseURL overrides the upstream endpoint.
	BaseURL string `json:"base_url"`
	// CredPath overrides where the adapter looks for its credential.
	CredPath string `json:"cred_path"`
	// APIKey supplies a key directly instead of using stored OAuth.
	APIKey string `json:"api_key"`
	// Instructions overrides the harness preamble, where the adapter has one.
	Instructions string `json:"instructions"`

	// ================================================
	// Subprocess settings.
	Command   string   `json:"command"`
	Args      []string `json:"args"`
	Env       []string `json:"env"`
	WorkDir   string   `json:"work_dir"`
	Timeout   Duration `json:"timeout"`
	StripANSI bool     `json:"strip_ansi"`

	// ================================================
	// Models overrides the advertised catalogue. Required for "subprocess".
	Models []Model `json:"models"`
}

// =============================================================================
//  Provider.IsEnabled - whether this stanza should be loaded at all
// =============================================================================

func (p Provider) IsEnabled() bool { return p.Enabled == nil || *p.Enabled }

// =============================================================================
//  Model - one catalogue entry as the config file spells it
// =============================================================================

// Model is a catalogue entry in the config file.
type Model struct {
	ID           string   `json:"id"`
	UpstreamID   string   `json:"upstream_id"`
	Family       string   `json:"family"`
	ContextLen   int      `json:"context_length"`
	MaxOutput    int      `json:"max_output_tokens"`
	Capabilities []string `json:"capabilities"`
}

// =============================================================================
//  Model.ToCore - hands the entry to the rest of the server in its own shape
// =============================================================================

func (m Model) ToCore() core.Model {
	// ===============================
	// the config file's spelling stops at this boundary; everything past it
	// works with core.Model
	return core.Model{
		ID:           m.ID,
		UpstreamID:   m.UpstreamID,
		Family:       m.Family,
		ContextLen:   m.ContextLen,
		MaxOutput:    m.MaxOutput,
		Capabilities: m.Capabilities,
	}
}

// =============================================================================
//  defaultName - the routing prefix a stanza gets when it does not name itself
// =============================================================================

func defaultName(typ string) string {
	// ===============================
	// the vendor names and the adapter names are not the same word, so both
	// spellings a user might reasonably write are accepted here
	switch typ {
	case "codex", "openai":
		return "codex"
	case "anthropic", "claude":
		return "claude"
	case "mock":
		return "mock"
	case "subprocess":
		return "" // must be named explicitly
	}
	// ===============================
	// an empty name is the caller's signal that the type is not one we know
	return ""
}
