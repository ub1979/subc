// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/server/build.go
// Purpose       : Turning the configured provider stanzas into a live registry
// =============================================================================

package server

import (
	// ===============================
	// standard library
	"fmt"
	"log"

	// ===============================
	// own packages
	"github.com/idrak/subc/internal/config"
	"github.com/idrak/subc/internal/core"
	"github.com/idrak/subc/internal/provider"
	"github.com/idrak/subc/internal/provider/anthropic"
	"github.com/idrak/subc/internal/provider/codex"
	"github.com/idrak/subc/internal/provider/mock"
	"github.com/idrak/subc/internal/provider/subproc"
)

// =============================================================================
//  Build - constructs every enabled provider and the routing table over them
// =============================================================================

// Build constructs the registry described by cfg.
func Build(cfg *config.Config, logger *log.Logger) (*provider.Registry, error) {
	// ===============================
	// the registry is what every API surface routes through
	reg := provider.NewRegistry()

	// ================================================
	// adapter phase: one stanza in the config becomes one live provider
	for _, pc := range cfg.Providers {
		// ===============================
		// a disabled stanza is kept in the file as documentation, so skipping
		// it is normal rather than an error
		if !pc.IsEnabled() {
			continue
		}
		var p provider.Provider

		// ===============================
		// the file's own model spelling is translated once here, so no adapter
		// has to know about the config package
		models := make([]core.Model, 0, len(pc.Models))
		for _, m := range pc.Models {
			models = append(models, m.ToCore())
		}

		// ================================================
		// each adapter takes the settings that mean something to it and
		// ignores the rest of the stanza
		switch pc.Type {
		// ===============================
		// the ChatGPT subscription, reached through the Codex backend
		case "codex", "openai":
			p = codex.New(codex.Options{
				BackendURL:      pc.BaseURL,
				Models:          models,
				Instructions:    pc.Instructions,
				AuthPath:        pc.CredPath,
				CredentialsPath: cfg.CredentialsPath,
				APIKey:          pc.APIKey,
				Debug:           cfg.Debug,
			})
		// ===============================
		// the Claude subscription
		case "anthropic", "claude":
			p = anthropic.New(anthropic.Options{
				BaseURL:         pc.BaseURL,
				Models:          models,
				CredPath:        pc.CredPath,
				CredentialsPath: cfg.CredentialsPath,
				APIKey:          pc.APIKey,
				Debug:           cfg.Debug,
			})
		// ===============================
		// a CLI with no HTTP endpoint, served by running it; the name comes
		// from the stanza because such a provider has no name of its own
		case "subprocess":
			p = subproc.New(subproc.Options{
				ProviderName: pc.Name,
				Command:      pc.Command,
				Args:         pc.Args,
				Env:          pc.Env,
				WorkDir:      pc.WorkDir,
				Models:       models,
				Timeout:      pc.Timeout.Std(),
				StripANSI:    pc.StripANSI,
				Debug:        cfg.Debug,
			})
		// ===============================
		// the echo provider the tests and a first run lean on
		case "mock":
			p = mock.New()
		// ===============================
		// an unknown type is a typo in the config rather than something to
		// start the server without
		default:
			return nil, fmt.Errorf("unknown provider type %q", pc.Type)
		}

		// ===============================
		// the line is what tells the user, at start-up, which upstreams this
		// run will answer for
		reg.Register(p)
		logger.Printf("provider %-8s ready", p.Name())
	}

	// ================================================
	// aliases last, so a name may point at any provider registered above
	for from, to := range cfg.Aliases {
		reg.Alias(from, to)
	}
	return reg, nil
}
