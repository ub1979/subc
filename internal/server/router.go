// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/server/router.go
// Purpose       : Mounting the API surfaces behind the shared middleware
// =============================================================================

// Package server wires the configured providers to the API surfaces and
// applies the cross-cutting middleware.
package server

import (
	// ===============================
	// standard library
	"fmt"
	"log"
	"net/http"

	// ===============================
	// own packages
	"github.com/idrak/subc/internal/api/anthropicapi"
	"github.com/idrak/subc/internal/api/authapi"
	"github.com/idrak/subc/internal/api/helpapi"
	"github.com/idrak/subc/internal/api/ollamaapi"
	"github.com/idrak/subc/internal/api/openaiapi"
	"github.com/idrak/subc/internal/config"
	"github.com/idrak/subc/internal/credstore"
	"github.com/idrak/subc/internal/provider"
)

// =============================================================================
//  Router - the one handler the listener serves, surfaces and middleware alike
// =============================================================================

// Router builds the HTTP handler with all three surfaces mounted.
func Router(cfg *config.Config, reg *provider.Registry, logger *log.Logger) http.Handler {
	mux := http.NewServeMux()

	// ================================================
	// wire-format phase: the same registry answers in three dialects on one
	// port, so an app can be pointed here whichever one it speaks
	(&openaiapi.Handler{Registry: reg, Logger: logger}).Register(mux)
	(&anthropicapi.Handler{Registry: reg, Logger: logger}).Register(mux)
	(&ollamaapi.Handler{Registry: reg, Logger: logger}).Register(mux)

	// ================================================
	// the browser sign-in surface, which writes to the same credential store
	// the CLI's `subc login` uses — without this both would invalidate each
	// other's session
	authapi.CredentialsPath = credstore.SubcStorePath(cfg.CredentialsPath)
	(&authapi.Handler{Registry: reg, Logger: logger}).Register(mux)

	// ================================================
	// the help page: static, so it is served without a key even when api_key is
	// set (see with_auth.go); every call it makes still needs the key
	(&helpapi.Handler{}).Register(mux)

	// ================================================
	// probe phase: the two endpoints that answer "is anything there?"
	// ===============================
	// health reports on the providers; see health.go for why it is always 200
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		health(w, r, reg)
	})
	// Ollama clients probe the root to decide whether a server is present.
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		// ===============================
		// "GET /" also catches every unmatched path, so anything that is not
		// exactly the root is a 404 rather than a false "server is running"
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintln(w, "Ollama is running")
	})

	// ================================================
	// middleware phase: the wrapping runs bottom-up, so recovery is outermost
	// and sees a panic from anything below it, while auth is innermost and
	// runs only once CORS and the timeout are in place
	var h http.Handler = mux
	h = withAuth(cfg.APIKey, h)
	h = withCORS(cfg.AllowedOrigins, h)
	h = withTimeout(cfg.RequestTimeout.Std(), h)
	h = withLogging(logger, h)
	h = withRecovery(logger, h)
	return h
}
