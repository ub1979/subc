// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : cmd/subc/serve.go
// Purpose       : The serve subcommand, which runs the server until a signal
// =============================================================================

package main

import (
	// ===============================
	// standard library
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	// ===============================
	// own packages
	"github.com/idrak/subc/internal/logging"
	"github.com/idrak/subc/internal/server"
)

// =============================================================================
//  cmdServe - starts the server and shuts it down cleanly on a signal
// =============================================================================

func cmdServe(args []string) error {
	// ================================================
	// flag phase: serve adds one flag of its own to the shared set
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	var listen, addrFile *string
	var autoPort *bool
	cfg, path, err := loadConfig(fs, args, func(fs *flag.FlagSet) {
		listen = fs.String("listen", "", "override the bind address")
		autoPort = fs.Bool("auto-port", false, "if the port is busy, use the next free one")
		addrFile = fs.String("addr-file", "", "write the address actually bound to this file")
	})
	if err != nil {
		return err
	}
	// ===============================
	// an address given on the command line is re-validated, or --listen would
	// be a way around the rule that a public bind needs an api_key
	if listen != nil && *listen != "" {
		cfg.Listen = *listen
		if err := cfg.Validate(); err != nil {
			return err
		}
	}

	// ================================================
	// logging phase: where the lines go, and how much of a timestamp they need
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
	// ===============================
	// the sink rotates the file itself, so nothing outside has to care whether
	// this run writes to a file, the console, or both
	sink, closeLog, logErr := logging.Sink(cfg.LogFile, int64(cfg.LogMaxMB)<<20, cfg.LogKeep, console)
	defer closeLog()

	// ===============================
	// an unusable log file is a nuisance rather than a reason not to serve, so
	// it is reported through the logger that did come up
	logger := log.New(sink, "", flags)
	if logErr != nil {
		logger.Printf("warning: %v (continuing with console logging only)", logErr)
	}

	// ================================================
	// banner phase: saying which config is in force settles the most common
	// "why is it not doing what I configured" question before it is asked
	if _, statErr := os.Stat(path); statErr == nil {
		logger.Printf("config   %s", path)
	} else {
		logger.Printf("config   (defaults; run `subc init` to write one)")
	}
	if cfg.LogFile != "" {
		logger.Printf("log      %s", cfg.LogFile)
	}

	// ================================================
	// wiring phase: build the providers before binding the port, so a bad
	// config fails before anything is listening
	reg, err := server.Build(cfg, logger)
	if err != nil {
		return err
	}
	// ===============================
	// a server with no provider would answer every request with a 404 and look
	// broken, so say plainly what is wrong instead
	if len(reg.Providers()) == 0 {
		return errors.New("no providers are enabled; check the providers list in your config")
	}

	// ================================================
	// binding phase: the port is taken here, before the router exists, so a
	// busy port is reported as that and not as a half-started server
	ln, err := listenWithFallback(cfg.Listen, autoPort != nil && *autoPort)
	if err != nil {
		return fmt.Errorf("cannot listen on %s: %w (is another program using the port? "+
			"pick another with --listen, or let subc choose with --auto-port)", cfg.Listen, err)
	}

	// ===============================
	// the banner and the scripts must name the port actually in use, which
	// differs from the configured one whenever the fallback moved it
	if got := ln.Addr().String(); got != cfg.Listen {
		logger.Printf("port     %s was busy, using %s instead", cfg.Listen, got)
		cfg.Listen = got
	}
	if addrFile != nil {
		if err := writeAddrFile(*addrFile, cfg.Listen); err != nil {
			logger.Printf("warning: %v", err)
		}
	}

	handler := server.Router(cfg, reg, logger)
	srv := &http.Server{
		Handler: handler,
		// ===============================
		// a slow header is a stuck or hostile client; a slow body is a normal
		// long turn, which is why only the header is bounded
		ReadHeaderTimeout: 20 * time.Second,
		// No write timeout: it would cut long streaming turns off mid-answer.
		IdleTimeout: 120 * time.Second,
	}

	// ================================================
	// lifetime phase: the process ends on Ctrl-C or on a supervisor's SIGTERM,
	// and both must give in-flight turns a chance to finish
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// ===============================
	// the listener runs in its own goroutine so the signal above can be waited
	// on; the buffered channel keeps that goroutine from leaking if nobody is
	// left to read the error
	errCh := make(chan error, 1)
	go func() {
		// ===============================
		// the three base URLs are printed because pasting one into an app is
		// the entire setup step for the user
		logger.Printf("listening on http://%s", cfg.Listen)
		logger.Printf("  OpenAI-style base URL:  http://%s/v1", cfg.Listen)
		logger.Printf("  Ollama-style base URL:  http://%s", cfg.Listen)
		logger.Printf("  sign in:                http://%s/auth", cfg.Listen)
		// ===============================
		// an open loopback port is a deliberate choice, but the user should
		// know they made it
		if cfg.APIKey == "" {
			logger.Printf("  no api_key set: any local process may use this server")
		}
		// ===============================
		// a closed server is the normal end of Shutdown, not a failure worth
		// reporting
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			// Log before returning, so the reason is in the file too and not
			// only on the console the caller may have discarded.
			logger.Printf("fatal: %v", err)
			errCh <- err
		}
	}()

	// ===============================
	// whichever comes first: the port could not be bound, or the user asked us
	// to stop
	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	// ================================================
	// shutdown phase: in-flight turns get a bounded grace period, since a
	// streamed answer may still be arriving from upstream
	logger.Printf("shutting down on signal")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Printf("shutdown error: %v", err)
		return err
	}
	// ===============================
	// the line a start script looks for to tell a clean stop from a crash
	logger.Printf("stopped cleanly")
	return nil
}
