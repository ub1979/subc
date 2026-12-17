// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/config/config_test.go
// Purpose       : Exercises comment stripping, durations, loading and validation
// =============================================================================

package config

import (
	// ===============================
	// standard library
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// =============================================================================
//  TestStripComments - comments go, string contents stay exactly as written
// =============================================================================

func TestStripComments(t *testing.T) {
	// ===============================
	// the awkward cases are the ones where comment syntax appears inside a
	// string, which a naive stripper would mangle (a URL's "//" most of all)
	cases := []struct{ name, in, want string }{
		{"line comment", "{\"a\":1} // trailing\n", "{\"a\":1} \n"},
		{"block comment", "{/* gone */\"a\":1}", "{\"a\":1}"},
		{"url in string", `{"u":"http://x/y"}`, `{"u":"http://x/y"}`},
		{"block marker in string", `{"u":"a/*b*/c"}`, `{"u":"a/*b*/c"}`},
		{"escaped quote in string", `{"u":"a\" // not a comment"}`, `{"u":"a\" // not a comment"}`},
		{"unterminated line comment", "{} // end", "{} "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := string(stripComments([]byte(c.in))); got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

// =============================================================================
//  TestDurationUnmarshal - strings and bare seconds are both accepted
// =============================================================================

func TestDurationUnmarshal(t *testing.T) {
	// ===============================
	// the config documents "90s" but a hand-written file will just as often
	// have a bare number, so both forms must land on the same type
	cases := []struct {
		in      string
		want    time.Duration
		wantErr bool
	}{
		{`"90s"`, 90 * time.Second, false},
		{`"2m"`, 2 * time.Minute, false},
		{`30`, 30 * time.Second, false},
		{`1.5`, 1500 * time.Millisecond, false},
		{`"soon"`, 0, true},
		{`true`, 0, true},
	}
	for _, c := range cases {
		var d Duration
		err := json.Unmarshal([]byte(c.in), &d)
		if (err != nil) != c.wantErr {
			t.Fatalf("%s: err = %v, wantErr %v", c.in, err, c.wantErr)
		}
		if err == nil && d.Std() != c.want {
			t.Fatalf("%s: got %v, want %v", c.in, d.Std(), c.want)
		}
	}
}

// =============================================================================
//  TestIsLoopback - only genuinely local binds count as safe to leave open
// =============================================================================

func TestIsLoopback(t *testing.T) {
	cases := map[string]bool{
		"127.0.0.1:11434": true,
		"localhost:80":    true,
		"[::1]:8080":      true,
		":11434":          true, // empty host: Validate treats it as local
		"127.5.5.5:1":     true,
		"0.0.0.0:11434":   false,
		"192.168.0.2:1":   false,
		"example.com:1":   false,
	}
	for addr, want := range cases {
		if got := isLoopback(addr); got != want {
			t.Errorf("isLoopback(%q) = %v, want %v", addr, got, want)
		}
	}
}

// =============================================================================
//  TestValidate - the rules that stop an unsafe or unusable config starting
// =============================================================================

func TestValidate(t *testing.T) {
	cases := []struct {
		name    string
		cfg     Config
		wantErr string // substring; empty means valid
	}{
		{"defaults are valid", *Default(), ""},
		{"non-loopback without key", Config{Listen: "0.0.0.0:1", Providers: []Provider{{Type: "mock"}}}, "api_key"},
		{"non-loopback with key", Config{Listen: "0.0.0.0:1", APIKey: "k", Providers: []Provider{{Type: "mock"}}}, ""},
		{"missing type", Config{Providers: []Provider{{}}}, "type is required"},
		{"unknown type", Config{Providers: []Provider{{Type: "nope"}}}, "unknown type"},
		{"duplicate names", Config{Providers: []Provider{{Type: "codex"}, {Type: "openai"}}}, "duplicate"},
		{"subprocess needs a name", Config{Providers: []Provider{{Type: "subprocess", Command: "x"}}}, "unknown type"},
		{"subprocess needs a command", Config{Providers: []Provider{{Type: "subprocess", Name: "g", Models: []Model{{ID: "m"}}}}}, "command is required"},
		{"subprocess needs models", Config{Providers: []Provider{{Type: "subprocess", Name: "g", Command: "x"}}}, "models is required"},
		{"subprocess complete", Config{Providers: []Provider{{Type: "subprocess", Name: "g", Command: "x", Models: []Model{{ID: "m"}}}}}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := c.cfg
			err := cfg.Validate()
			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("err = %v, want it to contain %q", err, c.wantErr)
			}
		})
	}
}

// =============================================================================
//  TestValidateFillsDefaultListen - an empty listen means the Ollama port
// =============================================================================

func TestValidateFillsDefaultListen(t *testing.T) {
	cfg := Config{Providers: []Provider{{Type: "mock"}}}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != "127.0.0.1:11434" {
		t.Fatalf("Listen = %q", cfg.Listen)
	}
}

// =============================================================================
//  writeConfig - a config file in a temp dir
// =============================================================================

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// =============================================================================
//  TestLoad - missing file, commented file, replaced providers, bad files
// =============================================================================

func TestLoadMissingFileFallsBackOnlyWhenNotRequired(t *testing.T) {
	// ===============================
	// an absent optional config is the normal first-run state
	missing := filepath.Join(t.TempDir(), "nope.json")
	cfg, err := Load(missing, false)
	if err != nil || len(cfg.Providers) != 2 {
		t.Fatalf("optional: cfg=%v err=%v", cfg, err)
	}

	// ===============================
	// but a path the user named explicitly must not silently become defaults
	if _, err := Load(missing, true); err == nil {
		t.Fatal("required missing file should error")
	}
}

func TestLoadParsesCommentedFileAndReplacesDefaultProviders(t *testing.T) {
	path := writeConfig(t, `{
		// a comment
		"listen": "127.0.0.1:9999",
		"request_timeout": "45s",
		"aliases": {"gpt-4o": "codex/gpt-5"}, /* inline */
		"providers": [{"type": "mock"}]
	}`)
	cfg, err := Load(path, true)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != "127.0.0.1:9999" || cfg.RequestTimeout.Std() != 45*time.Second {
		t.Fatalf("unexpected cfg: %+v", cfg)
	}
	// ===============================
	// an explicit providers list replaces the defaults rather than adding
	if len(cfg.Providers) != 1 || cfg.Providers[0].Type != "mock" {
		t.Fatalf("providers = %+v", cfg.Providers)
	}
	if cfg.Aliases["gpt-4o"] != "codex/gpt-5" {
		t.Fatalf("aliases = %v", cfg.Aliases)
	}
}

func TestLoadEmptyProvidersFallsBackToDefaults(t *testing.T) {
	cfg, err := Load(writeConfig(t, `{"listen":"127.0.0.1:1"}`), true)
	if err != nil || len(cfg.Providers) != 2 {
		t.Fatalf("cfg=%+v err=%v", cfg, err)
	}
}

func TestLoadRejectsBadInput(t *testing.T) {
	if _, err := Load(writeConfig(t, `{not json`), true); err == nil || !strings.Contains(err.Error(), "parsing") {
		t.Fatalf("malformed: err = %v", err)
	}
	if _, err := Load(writeConfig(t, `{"listen":"0.0.0.0:1"}`), true); err == nil {
		t.Fatal("exposed listen without api_key should be refused at load")
	}
}

// =============================================================================
//  TestProvider helpers - enablement and name defaults
// =============================================================================

func TestProviderIsEnabled(t *testing.T) {
	off := false
	if !(Provider{}).IsEnabled() || (Provider{Enabled: &off}).IsEnabled() {
		t.Fatal("nil means enabled, explicit false means disabled")
	}
}

func TestDefaultName(t *testing.T) {
	cases := map[string]string{"codex": "codex", "openai": "codex", "anthropic": "claude", "claude": "claude", "mock": "mock", "subprocess": "", "x": ""}
	for in, want := range cases {
		if got := defaultName(in); got != want {
			t.Errorf("defaultName(%q) = %q, want %q", in, got, want)
		}
	}
}
