// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/config/config.go
// Purpose       : The Config the server runs from, by default or from a file
// =============================================================================

// Package config loads the server's configuration. The format is JSON with
// comments stripped, so that a hand-edited config can carry explanations.
package config

import (
	// ===============================
	// standard library
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

// =============================================================================
//  Config - every knob the server reads at start-up
// =============================================================================

// Config is the whole server configuration.
type Config struct {
	// ================================================
	// Listen is the bind address. It defaults to 127.0.0.1:11434 — Ollama's
	// port, so existing clients find this server without reconfiguration, and
	// loopback only, because these are the user's real subscription
	// credentials and must not be exposed to the network by accident.
	Listen string `json:"listen"`

	// ================================================
	// APIKey, when set, is required as `Authorization: Bearer <key>` on every
	// request. Required if Listen is not loopback.
	APIKey string `json:"api_key"`

	// ================================================
	// AllowedOrigins enables CORS for browser-based clients. "*" allows any.
	AllowedOrigins []string `json:"allowed_origins"`

	// ================================================
	// RequestTimeout bounds a single turn. Zero means no limit, which is the
	// right default for long agentic turns.
	RequestTimeout Duration `json:"request_timeout"`

	// ================================================
	// Aliases map a caller-facing model name onto "provider/model".
	Aliases map[string]string `json:"aliases"`

	// ================================================
	// DefaultModel is used when a client sends an empty model name.
	DefaultModel string `json:"default_model"`

	// ================================================
	// CredentialsPath overrides where subc keeps the credentials it obtains
	// itself. Defaults to ~/.config/subc/credentials.json.
	CredentialsPath string `json:"credentials_path"`

	// ================================================
	// Debug logs upstream event types and full error bodies. It never logs
	// credentials, but it does log prompts, so leave it off by default.
	Debug bool `json:"debug"`

	// ================================================
	// LogFile, when set, mirrors the log to a file as well as the console.
	// The start scripts set this; a foreground run leaves it empty.
	LogFile string `json:"log_file"`
	// LogMaxMB is the size at which the log file rotates. Default 10.
	LogMaxMB int `json:"log_max_mb"`
	// LogKeep is how many rotated generations to keep. Default 3.
	LogKeep int `json:"log_keep"`
	// LogQuiet suppresses console output when LogFile is set, so a
	// backgrounded server does not echo every line into its captured stream.
	LogQuiet bool `json:"log_quiet"`

	// ================================================
	// the upstreams this server is willing to route to; an empty list means
	// there is nothing to serve
	Providers []Provider `json:"providers"`
}

// =============================================================================
//  Default - the configuration a first run gets when there is no file
// =============================================================================

// Default returns the configuration used when no file exists: both known
// subscription providers enabled, listening on loopback.
func Default() *Config {
	// ===============================
	// loopback and Ollama's port, so a fresh install is both safe by default
	// and already findable by clients that expect Ollama
	return &Config{
		Listen: "127.0.0.1:11434",
		Providers: []Provider{
			{Type: "codex"},
			{Type: "anthropic"},
		},
	}
}

// =============================================================================
//  Load - reads a config file over the defaults
// =============================================================================

// Load reads a config file. A missing file at the default path is not an
// error — the defaults are good enough to start with.
func Load(path string, required bool) (*Config, error) {
	// ===============================
	// read the file first, so that "no file" can be told apart from
	// "unreadable file"
	buf, err := os.ReadFile(path)
	// ===============================
	// a missing file at the default path is the normal first-run state; only
	// a path the caller asked for by name makes its absence fatal
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && !required {
			return Default(), nil
		}
		return nil, err
	}

	// ================================================
	// merge phase: the defaults supply every field the file leaves out
	// ===============================
	// start from the defaults so an omitted field keeps its documented value
	cfg := Default()
	cfg.Providers = nil // an explicit file replaces the default provider set
	// ===============================
	// comments are stripped before decoding, since a hand-edited config is
	// expected to explain itself and encoding/json would refuse them
	if err := json.Unmarshal(stripComments(buf), cfg); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	// ===============================
	// a file that mentions no provider is asking for the standard pair rather
	// than for a server with nothing to serve
	if len(cfg.Providers) == 0 {
		cfg.Providers = Default().Providers
	}

	// ================================================
	// refuse an unsafe or unusable file here rather than at the first request
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}
