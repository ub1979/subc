// Command subc serves your existing LLM subscriptions over a local API that
// speaks the OpenAI, Anthropic and Ollama wire formats.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/idrak/subc/internal/config"
	"github.com/idrak/subc/internal/credstore"
	"github.com/idrak/subc/internal/logging"
	"github.com/idrak/subc/internal/provider"
	"github.com/idrak/subc/internal/server"
)

const version = "0.1.0"

func main() {
	log.SetFlags(log.Ltime)

	cmd := "serve"
	args := os.Args[1:]
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}

	var err error
	switch cmd {
	case "serve":
		err = cmdServe(args)
	case "doctor":
		err = cmdDoctor(args)
	case "models":
		err = cmdModels(args)
	case "login":
		err = cmdLogin(args)
	case "logout":
		err = cmdLogout(args)
	case "auth":
		err = cmdAuth(args)
	case "init":
		err = cmdInit(args)
	case "version", "--version", "-v":
		fmt.Printf("subc %s\n", version)
	case "help", "--help", "-h":
		usage()
	default:
		usage()
		err = fmt.Errorf("unknown command %q", cmd)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `subc — serve your LLM subscriptions as a local API

Usage:
  subc serve   [--config PATH] [--listen ADDR] [--debug]   start the server (default)
  subc login   <provider> [--manual] [--no-browser]        sign in to a subscription
  subc logout  <provider>                                  remove subc's credential
  subc auth    [--config PATH]                             show sign-in state
  subc doctor  [--config PATH]                             check providers end to end
  subc models  [--config PATH]                             list everything servable
  subc init    [--config PATH] [--force]                   write a starter config
  subc version

Sign in once with 'subc login codex', or start the server and open
http://127.0.0.1:11434/auth in a browser. No vendor CLI is required.

The server speaks three wire formats at once, all on the same port:
  OpenAI      POST /v1/chat/completions, GET /v1/models
  Anthropic   POST /v1/messages
  Ollama      POST /api/chat, POST /api/generate, GET /api/tags

Point any app's "API base URL" at http://127.0.0.1:11434/v1 (OpenAI-style)
or at http://127.0.0.1:11434 (Ollama-style).
`)
}

func loadConfig(fs *flag.FlagSet, args []string, extra func(*flag.FlagSet)) (*config.Config, string, error) {
	path := fs.String("config", config.DefaultPath(), "path to the config file")
	debug := fs.Bool("debug", false, "log upstream events and full error bodies")
	logFile := fs.String("log", "", "also write the log to this file (rotates at 10MB)")
	quiet := fs.Bool("quiet", false, "with --log, write only to the file and not the console")
	if extra != nil {
		extra(fs)
	}
	if err := fs.Parse(args); err != nil {
		return nil, "", err
	}
	cfg, err := config.Load(*path, false)
	if err != nil {
		return nil, "", err
	}
	if *debug {
		cfg.Debug = true
	}
	if *logFile != "" {
		cfg.LogFile = *logFile
	}
	if *quiet {
		cfg.LogQuiet = true
	}
	return cfg, *path, nil
}

func cmdServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	var listen *string
	cfg, path, err := loadConfig(fs, args, func(fs *flag.FlagSet) {
		listen = fs.String("listen", "", "override the bind address")
	})
	if err != nil {
		return err
	}
	if listen != nil && *listen != "" {
		cfg.Listen = *listen
		if err := cfg.Validate(); err != nil {
			return err
		}
	}

	// Timestamps carry the date once a log is written to a file, since a
	// rotated log spans days and "10:42" alone would be unreadable.
	flags := log.Ltime
	if cfg.LogFile != "" {
		flags = log.LstdFlags
	}
	// When the server is started in the background the console goes nowhere
	// useful, and duplicating every line into the captured stream would make
	// that file a copy of the log rather than a record of crashes.
	var console io.Writer = os.Stderr
	if cfg.LogQuiet && cfg.LogFile != "" {
		console = nil
	}
	sink, closeLog, logErr := logging.Sink(cfg.LogFile, int64(cfg.LogMaxMB)<<20, cfg.LogKeep, console)
	defer closeLog()

	logger := log.New(sink, "", flags)
	if logErr != nil {
		logger.Printf("warning: %v (continuing with console logging only)", logErr)
	}

	if _, statErr := os.Stat(path); statErr == nil {
		logger.Printf("config   %s", path)
	} else {
		logger.Printf("config   (defaults; run `subc init` to write one)")
	}
	if cfg.LogFile != "" {
		logger.Printf("log      %s", cfg.LogFile)
	}

	reg, err := server.Build(cfg, logger)
	if err != nil {
		return err
	}
	if len(reg.Providers()) == 0 {
		return errors.New("no providers are enabled; check the providers list in your config")
	}

	handler := server.Router(cfg, reg, logger)
	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           handler,
		ReadHeaderTimeout: 20 * time.Second,
		// No write timeout: it would cut long streaming turns off mid-answer.
		IdleTimeout: 120 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		logger.Printf("listening on http://%s", cfg.Listen)
		logger.Printf("  OpenAI-style base URL:  http://%s/v1", cfg.Listen)
		logger.Printf("  Ollama-style base URL:  http://%s", cfg.Listen)
		logger.Printf("  sign in:                http://%s/auth", cfg.Listen)
		if cfg.APIKey == "" {
			logger.Printf("  no api_key set: any local process may use this server")
		}
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			// Log before returning, so the reason is in the file too and not
			// only on the console the caller may have discarded.
			logger.Printf("fatal: %v", err)
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	logger.Printf("shutting down on signal")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Printf("shutdown error: %v", err)
		return err
	}
	logger.Printf("stopped cleanly")
	return nil
}

func cmdDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	cfg, path, err := loadConfig(fs, args, nil)
	if err != nil {
		return err
	}

	reg, err := buildQuiet(cfg)
	if err != nil {
		return err
	}

	fmt.Printf("config: %s\n", path)
	if _, statErr := os.Stat(path); statErr != nil {
		fmt.Printf("        (not present; using defaults)\n")
	}
	fmt.Printf("listen: %s\n\n", cfg.Listen)

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "PROVIDER\tSTATUS\tDETAIL")
	failures := 0
	for _, p := range reg.Providers() {
		if err := p.Health(ctx); err != nil {
			failures++
			fmt.Fprintf(w, "%s\tnot ready\t%s\n", p.Name(), oneLine(err.Error()))
			continue
		}
		models, _ := p.Models(ctx)
		fmt.Fprintf(w, "%s\tready\t%d model(s)\n", p.Name(), len(models))
	}
	w.Flush()

	if failures > 0 {
		fmt.Printf("\n%d provider(s) not ready — sign in and they will be:\n", failures)
		fmt.Printf("  subc login codex     for the ChatGPT subscription\n")
		fmt.Printf("  subc login claude    for the Claude subscription\n")
		fmt.Printf("\nOr start the server and open http://%s/auth in a browser.\n", cfg.Listen)
	}
	return nil
}

func cmdModels(args []string) error {
	fs := flag.NewFlagSet("models", flag.ContinueOnError)
	cfg, _, err := loadConfig(fs, args, nil)
	if err != nil {
		return err
	}
	reg, err := buildQuiet(cfg)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	models, err := reg.AllModels(ctx)
	if err != nil {
		return err
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "MODEL\tPROVIDER\tCONTEXT\tCAPABILITIES")
	for _, m := range models {
		caps := strings.Join(m.Capabilities, ",")
		if caps == "" {
			caps = "text"
		}
		fmt.Fprintf(w, "%s/%s\t%s\t%d\t%s\n", m.Provider, m.ID, m.Provider, m.ContextLen, caps)
	}
	return w.Flush()
}

func cmdInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	path := fs.String("config", config.DefaultPath(), "where to write the config")
	force := fs.Bool("force", false, "overwrite an existing config")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if _, err := os.Stat(*path); err == nil && !*force {
		return fmt.Errorf("%s already exists; pass --force to overwrite it", *path)
	}
	if err := os.MkdirAll(dir(*path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(*path, []byte(starterConfig), 0o600); err != nil {
		return err
	}
	fmt.Printf("wrote %s\n", *path)
	return nil
}

// buildQuiet constructs the registry without the startup logging.
func buildQuiet(cfg *config.Config) (*provider.Registry, error) {
	return server.Build(cfg, log.New(io_discard{}, "", 0))
}

func credentialsPathFor(cfg *config.Config) string {
	return credstore.SubcStorePath(cfg.CredentialsPath)
}

func dir(p string) string {
	if i := strings.LastIndex(p, "/"); i > 0 {
		return p[:i]
	}
	return "."
}

func oneLine(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > 110 {
		s = s[:107] + "..."
	}
	return s
}

type io_discard struct{}

func (io_discard) Write(p []byte) (int, error) { return len(p), nil }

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
