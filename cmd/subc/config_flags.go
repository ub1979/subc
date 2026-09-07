// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : cmd/subc/config_flags.go
// Purpose       : The flags every subcommand shares, resolved into a Config
// =============================================================================

package main

import (
	// ===============================
	// standard library
	"flag"

	// ===============================
	// own packages
	"github.com/idrak/subc/internal/config"
)

// =============================================================================
//  loadConfig - defines the common flags and loads the config they point at
// =============================================================================

func loadConfig(fs *flag.FlagSet, args []string, extra func(*flag.FlagSet)) (*config.Config, string, error) {
	// ================================================
	// the four flags every subcommand accepts, so that `--config` and
	// `--debug` mean the same thing wherever they are typed
	path := fs.String("config", config.DefaultPath(), "path to the config file")
	debug := fs.Bool("debug", false, "log upstream events and full error bodies")
	logFile := fs.String("log", "", "also write the log to this file (rotates at 10MB)")
	quiet := fs.Bool("quiet", false, "with --log, write only to the file and not the console")

	// ===============================
	// a subcommand's own flags are registered before parsing, since flag
	// refuses anything it has not been told about
	if extra != nil {
		extra(fs)
	}
	if err := fs.Parse(args); err != nil {
		return nil, "", err
	}

	// ===============================
	// a missing file is not fatal here: the defaults are enough to run, and
	// `subc init` is how a user opts into a file
	cfg, err := config.Load(*path, false)
	if err != nil {
		return nil, "", err
	}

	// ================================================
	// override phase: a flag beats the file, because it is what the user typed
	// just now — and only a flag that was actually given overrides anything
	if *debug {
		cfg.Debug = true
	}
	if *logFile != "" {
		cfg.LogFile = *logFile
	}
	if *quiet {
		cfg.LogQuiet = true
	}

	// ===============================
	// the path travels back so a subcommand can tell the user which config it
	// is actually working from
	return cfg, *path, nil
}
