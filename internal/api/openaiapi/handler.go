// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/openaiapi/handler.go
// Purpose       : Entry point for the OpenAI-compatible routes
// =============================================================================

// Package openaiapi implements the OpenAI Chat Completions surface, which is
// the format the widest range of third-party apps already speak.
package openaiapi

import (
	// ===============================
	// standard library
	"encoding/json"
	"log"
	"net/http"

	// ===============================
	// own packages
	"github.com/idrak/subc/internal/core"
	"github.com/idrak/subc/internal/provider"
)

// =============================================================================
//  Handler - serves the OpenAI-compatible routes
// =============================================================================

// Handler serves the OpenAI-compatible routes.
type Handler struct {
	// ================================================
	// the registry owns model-name resolution, so this surface never needs to
	// know which provider a name belongs to
	Registry *provider.Registry

	// ================================================
	// optional: a nil logger means a mid-stream failure is reported to the
	// client but not recorded here
	Logger *log.Logger
}

// =============================================================================
//  Handler.Register - mounts this surface's routes on a mux
// =============================================================================

// Register mounts the routes on mux.
func (h *Handler) Register(mux *http.ServeMux) {
	// ===============================
	// the three routes an OpenAI client expects to find; the trailing "..."
	// on the model id lets a prefixed name such as "openai/gpt-4o" through
	// with its slash intact
	mux.HandleFunc("POST /v1/chat/completions", h.chatCompletions)
	mux.HandleFunc("GET /v1/models", h.listModels)
	mux.HandleFunc("GET /v1/models/{id...}", h.getModel)
}

// =============================================================================
//  Handler.chatCompletions - the /v1/chat/completions request path
// =============================================================================

func (h *Handler) chatCompletions(w http.ResponseWriter, r *http.Request) {
	// ===============================
	// the cap bounds a single body rather than the conversation: inlined
	// images make legitimate requests large, so it is generous rather than
	// tight
	var req chatRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<20))
	if err := dec.Decode(&req); err != nil {
		writeError(w, core.Errorf(400, "invalid_request_error", "could not parse request body: %v", err))
		return
	}

	// ===============================
	// everything downstream works in canonical terms, so the vendor shape
	// stops here
	cr, err := req.toCore()
	if err != nil {
		writeError(w, core.AsError(err))
		return
	}

	// ===============================
	// the client's name for the model and the upstream's name for it are not
	// the same string, and the response has to echo the client's
	p, upstream, err := h.Registry.Resolve(r.Context(), cr.Model)
	if err != nil {
		writeError(w, core.AsError(err))
		return
	}
	clientModel := cr.Model
	cr.Model = upstream

	// ===============================
	// this is the last point at which a failure can still set the HTTP status,
	// because everything after it may already have written a stream
	stream, err := p.Chat(r.Context(), cr)
	if err != nil {
		writeError(w, core.AsError(err))
		return
	}

	// ===============================
	// usage totals cost an extra final chunk, which older clients do not
	// expect, so they are sent only when asked for
	includeUsage := req.StreamOptions != nil && req.StreamOptions.IncludeUsage

	// ===============================
	// the same core stream is rendered either as SSE frames or as one
	// collected JSON body, depending on what the client asked for
	if req.Stream {
		h.streamResponse(w, r, stream, clientModel, includeUsage)
		return
	}
	h.blockingResponse(w, stream, clientModel)
}

// =============================================================================
//  Handler.logf - records a fault that the response can no longer report
// =============================================================================

func (h *Handler) logf(format string, a ...any) {
	// ===============================
	// the logger is optional, so callers can log unconditionally without
	// guarding every call site
	if h.Logger != nil {
		h.Logger.Printf(format, a...)
	}
}
