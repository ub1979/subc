// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/ollamaapi/handler.go
// Purpose       : the handler that serves the Ollama-compatible routes off a
//                 provider registry
// =============================================================================

// Package ollamaapi implements the subset of Ollama's HTTP API that apps
// actually use for chat, so that anything already pointed at a local Ollama
// can be pointed here instead.
//
// Note the wire format: Ollama streams newline-delimited JSON objects, not
// Server-Sent Events. Clients read it with a JSON decoder in a loop, so an
// SSE-shaped response would fail to parse.
package ollamaapi

import (
	// ===============================
	// standard library
	"log"
	"net/http"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/provider"
)

// =============================================================================
//  Handler - the Ollama-compatible HTTP surface over a provider registry
// =============================================================================

type Handler struct {
	// ================================================
	// every route resolves a client-supplied model name through the registry,
	// which decides which subscription provider answers it
	Registry *provider.Registry

	// ================================================
	// optional: a nil logger means the server runs silently rather than
	// panicking on the first mid-stream error
	Logger *log.Logger
}

// =============================================================================
//  Register - mounts the Ollama routes an unmodified client expects to find
// =============================================================================

func (h *Handler) Register(mux *http.ServeMux) {
	// ===============================
	// model discovery: clients call these to populate a model picker before
	// they will let the user send anything
	mux.HandleFunc("GET /api/tags", h.tags)
	mux.HandleFunc("GET /api/version", h.version)
	mux.HandleFunc("GET /api/ps", h.ps)

	// ===============================
	// the two completion endpoints, which are the reason this package exists
	mux.HandleFunc("POST /api/chat", h.chat)
	mux.HandleFunc("POST /api/generate", h.generate)

	// ===============================
	// per-model detail, read by clients that gate features on capabilities
	mux.HandleFunc("POST /api/show", h.show)

	// ===============================
	// Model management is meaningless here: nothing is downloaded or stored.
	for _, p := range []string{"POST /api/pull", "POST /api/push", "POST /api/create", "DELETE /api/delete", "POST /api/copy"} {
		// ===============================
		// answering with an explicit refusal beats a 404, which a client would
		// read as "this is not an Ollama server at all"
		mux.HandleFunc(p, h.unsupported)
	}
}

// =============================================================================
//  logf - records a server-side note when a logger was supplied
// =============================================================================

func (h *Handler) logf(format string, a ...any) {
	// ===============================
	// the logger is optional, so the nil check is the feature rather than a
	// defensive afterthought
	if h.Logger != nil {
		h.Logger.Printf(format, a...)
	}
}
