// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/authapi/errors.go
// Purpose       : How a sign-in route reports its outcome to caller or log
// =============================================================================

package authapi

import (
	// ===============================
	// standard library
	"encoding/json"
	"net/http"
)

// =============================================================================
//  writeJSON - the one reply shape every sign-in route answers with
// =============================================================================

// writeJSON sends v as the JSON body of a response with the given status.
func writeJSON(w http.ResponseWriter, status int, v any) {
	// ===============================
	// the header has to be set before the status is written, or Go picks a
	// content type by sniffing the body
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	// ===============================
	// the status line is already gone by now, so a failed encode has nowhere
	// left to be reported to the client
	_ = json.NewEncoder(w).Encode(v)
}

// =============================================================================
//  writeErr - the failure form of that same reply shape
// =============================================================================

// writeErr sends msg as an error body with the given status.
func writeErr(w http.ResponseWriter, status int, msg string) {
	// ===============================
	// every failure carries the reason under "error", which is the field the
	// page shows to the user verbatim
	writeJSON(w, status, map[string]any{"error": msg})
}

// =============================================================================
//  logf - the handler's log line, silent when no logger was supplied
// =============================================================================

// logf writes to the handler's logger when it has one.
func (h *Handler) logf(format string, a ...any) {
	// ===============================
	// a Handler built without a logger is a valid one, so logging is a
	// no-op rather than a panic
	if h.Logger != nil {
		h.Logger.Printf(format, a...)
	}
}
