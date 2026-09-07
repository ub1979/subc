// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/ollamaapi/meta.go
// Purpose       : reports this server's own state to the Ollama clients that
//                 probe for it before they will talk
// =============================================================================

package ollamaapi

import (
	// ===============================
	// standard library
	"net/http"
)

// =============================================================================
//  reportedVersion - the Ollama version this server claims to be
// =============================================================================

// reportedVersion is what /api/version claims. Clients gate features on this,
// so it must look like a recent Ollama rather than an empty string.
const reportedVersion = "0.5.7"

// =============================================================================
//  version - answers GET /api/version, the handshake clients probe with first
// =============================================================================

func (h *Handler) version(w http.ResponseWriter, _ *http.Request) {
	// ===============================
	// a fixed answer: there is no local runtime whose version could vary
	writeJSON(w, http.StatusOK, map[string]any{"version": reportedVersion})
}

// =============================================================================
//  ps - answers GET /api/ps, the list of models Ollama would have resident
// =============================================================================

// ps reports running models. Nothing is loaded locally, so the list is empty;
// clients treat that as "idle" rather than as an error.
func (h *Handler) ps(w http.ResponseWriter, _ *http.Request) {
	// ===============================
	// an empty slice rather than null, because a client iterating the field
	// without a nil check would fault on the latter
	writeJSON(w, http.StatusOK, map[string]any{"models": []any{}})
}
