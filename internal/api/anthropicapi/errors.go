// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/anthropicapi/errors.go
// Purpose       : Writes this surface's JSON response and error bodies
// =============================================================================

package anthropicapi

import (
	// ===============================
	// standard library
	"encoding/json"
	"net/http"

	// ===============================
	// own packages
	"github.com/idrak/subc/internal/core"
)

// =============================================================================
//  errorBody - the error object Anthropic SDKs classify a failure from
// =============================================================================

func errorBody(e *core.Error) map[string]any {
	// ===============================
	// SDKs pick which exception to raise from the type string, so a missing
	// one is derived from the status rather than left blank
	t := e.Type
	if t == "" {
		switch {
		case e.Status == 401 || e.Status == 403:
			t = "authentication_error"
		case e.Status == 404:
			t = "not_found_error"
		case e.Status == 429:
			t = "rate_limit_error"
		case e.Status >= 500:
			t = "api_error"
		default:
			t = "invalid_request_error"
		}
	}

	// ===============================
	// this format carries no code or param field, so the type and the message
	// are the whole of what a client gets
	return map[string]any{"type": t, "message": e.Message}
}

// =============================================================================
//  writeError - sends a failure as a status code plus an error body
// =============================================================================

func writeError(w http.ResponseWriter, e *core.Error) {
	// ===============================
	// an unset or nonsensical status would make net/http panic or send a
	// success code for a failure, so anything out of range becomes a 500
	status := e.Status
	if status < 400 || status > 599 {
		status = 500
	}

	// ===============================
	// the outer type is what distinguishes an error body from a message body,
	// since both arrive on the same route
	writeJSON(w, status, map[string]any{"type": "error", "error": errorBody(e)})
}

// =============================================================================
//  writeJSON - the single place a non-streamed body is written
// =============================================================================

func writeJSON(w http.ResponseWriter, status int, v any) {
	// ===============================
	// the header has to be set before the status is written, or net/http sends
	// the default content type instead
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	// ===============================
	// the status line has already gone out, so a write failure here can no
	// longer be reported to the client
	_ = json.NewEncoder(w).Encode(v)
}
