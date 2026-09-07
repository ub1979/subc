// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/config/paths.go
// Purpose       : Where subc looks for its config file when nobody says
// =============================================================================

package config

import (
	// ===============================
	// standard library
	"os"
)

// =============================================================================
//  DefaultPath - the config file used when --config is not given
// =============================================================================

// DefaultPath is where the server looks when no --config is given.
func DefaultPath() string {
	// ===============================
	// the environment wins, so a service manager can point a run at its own
	// config without editing anyone's home directory
	if p := os.Getenv("SUBC_CONFIG"); p != "" {
		return p
	}
	// ===============================
	// with no home to anchor to, the working directory is the only place left
	// that a run can reasonably read
	home, err := os.UserHomeDir()
	if err != nil {
		return "subc.json"
	}
	// ===============================
	// the XDG-style location, which is also where `subc init` writes
	return home + "/.config/subc/config.json"
}
