// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/ollamaapi/errors.go
// Purpose       : the one place this package turns a value or a failure into a
//                 JSON response body
// =============================================================================

package ollamaapi

import (
	// ===============================
	// standard library
	"encoding/json"
	"net/http"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/core"
)

// =============================================================================
//  writeError - reports a failure in the flat shape Ollama clients read
// =============================================================================

func writeError(w http.ResponseWriter, e *core.Error) {
	// ================================================
	// a core error carries a status from wherever it was raised, and a status
	// outside the error range would be sent as a success the client then tries
	// to parse as an answer
	status := e.Status
	if status < 400 || status > 599 {
		status = 500
	}

	// ===============================
	// Ollama's error body is a single "error" string, so only the message
	// travels; the code stays in the log
	writeJSON(w, status, map[string]any{"error": e.Message})
}

// =============================================================================
//  writeJSON - writes one complete JSON object as the whole response
// =============================================================================

func writeJSON(w http.ResponseWriter, status int, v any) {
	// ===============================
	// the header has to be set before the status, which commits the response
	// and makes any later header change silently useless
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	// ===============================
	// the status is already sent, so a failure here has no channel left to be
	// reported on and is deliberately dropped
	_ = json.NewEncoder(w).Encode(v)
}
