// Package config loads the server's configuration. The format is JSON with
// comments stripped, so that a hand-edited config can carry explanations.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/idrak/subc/internal/core"
)

// Config is the whole server configuration.
type Config struct {
	// Listen is the bind address. It defaults to 127.0.0.1:11434 — Ollama's
	// port, so existing clients find this server without reconfiguration, and
	// loopback only, because these are the user's real subscription
	// credentials and must not be exposed to the network by accident.
	Listen string `json:"listen"`

	// APIKey, when set, is required as `Authorization: Bearer <key>` on every
	// request. Required if Listen is not loopback.
	APIKey string `json:"api_key"`

	// AllowedOrigins enables CORS for browser-based clients. "*" allows any.
	AllowedOrigins []string `json:"allowed_origins"`

	// RequestTimeout bounds a single turn. Zero means no limit, which is the
	// right default for long agentic turns.
	RequestTimeout Duration `json:"request_timeout"`

	// Aliases map a caller-facing model name onto "provider/model".
	Aliases map[string]string `json:"aliases"`

	// DefaultModel is used when a client sends an empty model name.
	DefaultModel string `json:"default_model"`

	// CredentialsPath overrides where subc keeps the credentials it obtains
	// itself. Defaults to ~/.config/subc/credentials.json.
	CredentialsPath string `json:"credentials_path"`

	// Debug logs upstream event types and full error bodies. It never logs
	// credentials, but it does log prompts, so leave it off by default.
	Debug bool `json:"debug"`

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

	Providers []Provider `json:"providers"`
}

// Provider is one configured upstream.
type Provider struct {
	// Type selects the adapter: "codex", "anthropic", "subprocess", "mock".
	Type string `json:"type"`
	// Name overrides the routing prefix. Defaults to the adapter's own name.
	Name string `json:"name"`
	// Enabled defaults to true; set false to keep a stanza without loading it.
	Enabled *bool `json:"enabled"`

	// BaseURL overrides the upstream endpoint.
	BaseURL string `json:"base_url"`
	// CredPath overrides where the adapter looks for its credential.
	CredPath string `json:"cred_path"`
	// APIKey supplies a key directly instead of using stored OAuth.
	APIKey string `json:"api_key"`
	// Instructions overrides the harness preamble, where the adapter has one.
	Instructions string `json:"instructions"`

	// Subprocess settings.
	Command   string   `json:"command"`
	Args      []string `json:"args"`
	Env       []string `json:"env"`
	WorkDir   string   `json:"work_dir"`
	Timeout   Duration `json:"timeout"`
	StripANSI bool     `json:"strip_ansi"`

	// Models overrides the advertised catalogue. Required for "subprocess".
	Models []Model `json:"models"`
}

func (p Provider) IsEnabled() bool { return p.Enabled == nil || *p.Enabled }

// Model is a catalogue entry in the config file.
type Model struct {
	ID           string   `json:"id"`
	UpstreamID   string   `json:"upstream_id"`
	Family       string   `json:"family"`
	ContextLen   int      `json:"context_length"`
	MaxOutput    int      `json:"max_output_tokens"`
	Capabilities []string `json:"capabilities"`
}

func (m Model) ToCore() core.Model {
	return core.Model{
		ID:           m.ID,
		UpstreamID:   m.UpstreamID,
		Family:       m.Family,
		ContextLen:   m.ContextLen,
		MaxOutput:    m.MaxOutput,
		Capabilities: m.Capabilities,
	}
}

// Duration accepts either a number of seconds or a Go duration string.
type Duration time.Duration

func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		v, err := time.ParseDuration(s)
		if err != nil {
			return fmt.Errorf("invalid duration %q: %w", s, err)
		}
		*d = Duration(v)
		return nil
	}
	var n float64
	if err := json.Unmarshal(b, &n); err != nil {
		return errors.New("duration must be a string like \"90s\" or a number of seconds")
	}
	*d = Duration(time.Duration(n * float64(time.Second)))
	return nil
}

func (d Duration) Std() time.Duration { return time.Duration(d) }

// Default returns the configuration used when no file exists: both known
// subscription providers enabled, listening on loopback.
func Default() *Config {
	return &Config{
		Listen: "127.0.0.1:11434",
		Providers: []Provider{
			{Type: "codex"},
			{Type: "anthropic"},
		},
	}
}

// Load reads a config file. A missing file at the default path is not an
// error — the defaults are good enough to start with.
func Load(path string, required bool) (*Config, error) {
	buf, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && !required {
			return Default(), nil
		}
		return nil, err
	}

	cfg := Default()
	cfg.Providers = nil // an explicit file replaces the default provider set
	if err := json.Unmarshal(stripComments(buf), cfg); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	if len(cfg.Providers) == 0 {
		cfg.Providers = Default().Providers
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (c *Config) Validate() error {
	if c.Listen == "" {
		c.Listen = "127.0.0.1:11434"
	}
	if !isLoopback(c.Listen) && c.APIKey == "" {
		return fmt.Errorf("listen address %q is not loopback, so api_key must be set: "+
			"without it, anyone who can reach this port can spend your subscription", c.Listen)
	}
	seen := map[string]bool{}
	for i, p := range c.Providers {
		if p.Type == "" {
			return fmt.Errorf("providers[%d]: type is required", i)
		}
		name := p.Name
		if name == "" {
			name = defaultName(p.Type)
		}
		if name == "" {
			return fmt.Errorf("providers[%d]: unknown type %q", i, p.Type)
		}
		if seen[name] {
			return fmt.Errorf("providers[%d]: duplicate provider name %q", i, name)
		}
		seen[name] = true
		if p.Type == "subprocess" {
			if p.Command == "" {
				return fmt.Errorf("providers[%d] (%s): command is required for a subprocess provider", i, name)
			}
			if len(p.Models) == 0 {
				return fmt.Errorf("providers[%d] (%s): models is required for a subprocess provider, "+
					"since a CLI cannot be asked what it serves", i, name)
			}
		}
	}
	return nil
}

func defaultName(typ string) string {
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
	return ""
}

func isLoopback(addr string) bool {
	host := addr
	if i := strings.LastIndex(addr, ":"); i >= 0 {
		host = addr[:i]
	}
	host = strings.Trim(host, "[]")
	switch host {
	case "", "localhost", "127.0.0.1", "::1":
		return true
	}
	return strings.HasPrefix(host, "127.")
}

// stripComments removes // and /* */ comments that appear outside string
// literals, so a config file can be annotated.
func stripComments(b []byte) []byte {
	out := make([]byte, 0, len(b))
	inString, inLine, inBlock, escaped := false, false, false, false

	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		case inLine:
			if c == '\n' {
				inLine = false
				out = append(out, c)
			}
		case inBlock:
			if c == '*' && i+1 < len(b) && b[i+1] == '/' {
				inBlock = false
				i++
			}
		case inString:
			out = append(out, c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
		case c == '"':
			inString = true
			out = append(out, c)
		case c == '/' && i+1 < len(b) && b[i+1] == '/':
			inLine = true
			i++
		case c == '/' && i+1 < len(b) && b[i+1] == '*':
			inBlock = true
			i++
		default:
			out = append(out, c)
		}
	}
	return out
}

// DefaultPath is where the server looks when no --config is given.
func DefaultPath() string {
	if p := os.Getenv("SUBC_CONFIG"); p != "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "subc.json"
	}
	return home + "/.config/subc/config.json"
}
