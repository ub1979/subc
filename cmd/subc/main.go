// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : cmd/subc/main.go
// Purpose       : The entry point that routes a command line to its subcommand
// =============================================================================

// Command subc serves your existing LLM subscriptions over a local API that
// speaks the OpenAI, Anthropic and Ollama wire formats.
package main

import (
	// ===============================
	// standard library
	"fmt"
	"log"
	"os"
	"strings"
)

// =============================================================================
//  version - the build's own version, reported by `subc version`
// =============================================================================

const version = "0.1.0"

// =============================================================================
//  main - picks the subcommand and turns a returned error into an exit code
// =============================================================================

func main() {
	// ===============================
	// a time is enough on a console run; the file sink adds the date itself
	log.SetFlags(log.Ltime)

	// ================================================
	// dispatch phase: the first bare word is the subcommand, and everything
	// after it belongs to that subcommand's own flag set
	// ===============================
	// serving is the common case, so `subc` with only flags still serves
	cmd := "serve"
	args := os.Args[1:]
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}

	// ===============================
	// every subcommand reports failure the same way, by returning an error, so
	// the exit path below is the only place that talks about exit codes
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
	// ===============================
	// a mistyped command gets the usage text as well as the complaint, since
	// the right spelling is usually one line away
	default:
		usage()
		err = fmt.Errorf("unknown command %q", cmd)
	}

	// ================================================
	// exit phase: the error goes to stderr so that a subcommand's own output
	// on stdout stays pipeable
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

// =============================================================================
//  usage - the help text, which doubles as the getting-started guide
// =============================================================================

func usage() {
	// ===============================
	// stderr, so that piping a subcommand's real output is never polluted by
	// the help text
	fmt.Fprint(os.Stderr, `subc — serve your LLM subscriptions as a local API

Usage:
  subc serve   [--config PATH] [--listen ADDR] [--auto-port] [--addr-file PATH] [--debug]
                                         start the server (default)
  subc login   <provider> [--manual] [--no-browser]        sign in to a subscription
  subc logout  <provider>                                  remove subc's credential
  subc auth    [--config PATH]                             show sign-in state
  subc doctor  [--config PATH]                             check providers end to end
  subc models  [--config PATH] [--json]                    list everything servable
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
