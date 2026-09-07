// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/anthropicapi/handler.go
// Purpose       : Entry point for the Anthropic /v1/messages route
// =============================================================================

// Package anthropicapi implements the Anthropic Messages surface, so that
// Claude Code itself and any Anthropic-SDK app can point at this server.
package anthropicapi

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
//  Handler - serves the Anthropic-compatible route
// =============================================================================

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
//  Handler.Register - mounts this surface's route on a mux
// =============================================================================

func (h *Handler) Register(mux *http.ServeMux) {
	// ===============================
	// the Messages API is the single route an Anthropic SDK needs; model
	// discovery is not part of what this surface promises
	mux.HandleFunc("POST /v1/messages", h.messages)
}

// =============================================================================
//  Handler.messages - the /v1/messages request path
// =============================================================================

func (h *Handler) messages(w http.ResponseWriter, r *http.Request) {
	// ===============================
	// the cap bounds a single body rather than the conversation: inlined
	// images make legitimate requests large, so it is generous rather than
	// tight
	var req messagesRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<20))
	if err := dec.Decode(&req); err != nil {
		writeError(w, core.Errorf(400, "invalid_request_error", "could not parse request body: %v", err))
		return
	}

	// ===============================
	// this format makes max_tokens mandatory, and rejecting it here gives a
	// clearer message than whatever the upstream provider would say
	if req.MaxTokens <= 0 {
		writeError(w, core.Errorf(400, "invalid_request_error", "max_tokens is required and must be positive"))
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
	// the check is made after translation because a request can arrive with
	// turns that all decode to nothing, and providers reject an empty history
	if len(cr.Messages) == 0 {
		writeError(w, core.Errorf(400, "invalid_request_error", "messages must not be empty"))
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
	// the same core stream is rendered either as SSE events or as one
	// collected JSON body, depending on what the client asked for
	if req.Stream {
		h.streamResponse(w, r, stream, clientModel)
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
