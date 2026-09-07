// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : cmd/subc/init.go
// Purpose       : The init subcommand, which writes a starter config
// =============================================================================

package main

import (
	// ===============================
	// standard library
	"flag"
	"fmt"
	"os"

	// ===============================
	// own packages
	"github.com/idrak/subc/internal/config"
)

// =============================================================================
//  starterConfig - the annotated config a first run is given to edit
// =============================================================================

// The comments are the point of this template: the config parser strips them
// before decoding, so the file can explain each knob where the user meets it.
const starterConfig = `{
  // Loopback only. If you change this to expose the server beyond this
  // machine, api_key becomes mandatory — these are your real subscription
  // credentials and anyone who can reach the port can spend them.
  "listen": "127.0.0.1:11434",
  "api_key": "",

  // Where subc keeps the credentials it obtains itself.
  // Default: ~/.config/subc/credentials.json (mode 600).
  // "credentials_path": "",

  // Uncomment to allow browser-based clients.
  // "allowed_origins": ["*"],

  "providers": [
    { "type": "codex" },
    { "type": "anthropic" }

    // A CLI with no mapped HTTP endpoint can still be served by running it.
    // Text only: no tool calls, no token counts.
    // ,{
    //   "type": "subprocess",
    //   "name": "gemini",
    //   "command": "gemini",
    //   "args": ["-m", "{{model}}", "-p", "{{prompt}}"],
    //   "strip_ansi": true,
    //   "models": [{ "id": "gemini-2.5-pro", "context_length": 1000000 }]
    // }
  ],

  // Map names your apps already send onto what this server serves.
  "aliases": {
    "gpt-4o": "codex/gpt-5",
    "gpt-4": "codex/gpt-5"
  }
}
`

// =============================================================================
//  cmdInit - writes a starter config without ever clobbering one by accident
// =============================================================================

func cmdInit(args []string) error {
	// ===============================
	// init does not load a config, so it defines its own flags rather than
	// borrowing the shared set
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	path := fs.String("config", config.DefaultPath(), "where to write the config")
	force := fs.Bool("force", false, "overwrite an existing config")
	if err := fs.Parse(args); err != nil {
		return err
	}

	// ===============================
	// an existing config is the user's own work, so overwriting it has to be
	// asked for in as many words
	if _, err := os.Stat(*path); err == nil && !*force {
		return fmt.Errorf("%s already exists; pass --force to overwrite it", *path)
	}

	// ================================================
	// write phase: both modes are owner-only, because the file sits next to
	// the credentials and may itself carry an api_key
	if err := os.MkdirAll(dir(*path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(*path, []byte(starterConfig), 0o600); err != nil {
		return err
	}
	// ===============================
	// the path is echoed because the default location is not one the user
	// chose or is likely to remember
	fmt.Printf("wrote %s\n", *path)
	return nil
}
