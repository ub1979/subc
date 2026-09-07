// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : cmd/subc/helpers.go
// Purpose       : The small helpers shared by more than one subcommand
// =============================================================================

package main

import (
	// ===============================
	// standard library
	"log"
	"strings"

	// ===============================
	// own packages
	"github.com/idrak/subc/internal/config"
	"github.com/idrak/subc/internal/credstore"
	"github.com/idrak/subc/internal/provider"
	"github.com/idrak/subc/internal/server"
)

// =============================================================================
//  io_discard - a writer for the logger a non-serving subcommand must pass
// =============================================================================

type io_discard struct{}

// =============================================================================
//  io_discard.Write - swallows the line and reports it as fully written
// =============================================================================

func (io_discard) Write(p []byte) (int, error) { return len(p), nil }

// =============================================================================
//  buildQuiet - the same registry the server builds, without the banner lines
// =============================================================================

// buildQuiet constructs the registry without the startup logging.
func buildQuiet(cfg *config.Config) (*provider.Registry, error) {
	// ===============================
	// every subcommand but serve prints a table of its own, and the "provider
	// ready" lines would land in the middle of it
	return server.Build(cfg, log.New(io_discard{}, "", 0))
}

// =============================================================================
//  credentialsPathFor - where this config's credentials actually live
// =============================================================================

func credentialsPathFor(cfg *config.Config) string {
	// ===============================
	// the store owns the default, so the CLI and the browser sign-in page
	// never disagree about which file they mean
	return credstore.SubcStorePath(cfg.CredentialsPath)
}

// =============================================================================
//  dir - the directory part of a config path
// =============================================================================

func dir(p string) string {
	// ===============================
	// a bare filename has no directory to create, and a leading slash is the
	// root rather than an empty parent — hence the index must be past zero
	if i := strings.LastIndex(p, "/"); i > 0 {
		return p[:i]
	}
	// ===============================
	// the working directory is where a relative config path lands
	return "."
}

// =============================================================================
//  oneLine - squeezes an error into a single cell of a table
// =============================================================================

func oneLine(s string) string {
	// ===============================
	// a multi-line upstream error would break the column alignment that makes
	// several providers comparable
	s = strings.ReplaceAll(s, "\n", " ")
	// ===============================
	// long enough to keep the useful part, short enough to leave the terminal
	// width to the columns beside it
	if len(s) > 110 {
		s = s[:107] + "..."
	}
	return s
}
