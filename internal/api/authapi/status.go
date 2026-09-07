// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/authapi/status.go
// Purpose       : Reporting which providers are signed in
// =============================================================================

package authapi

import (
	// ===============================
	// standard library
	"net/http"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/provider"
)

// =============================================================================
//  status - answers the status route with the state of every provider
// =============================================================================

// status serves the JSON view of who is signed in.
func (h *Handler) status(w http.ResponseWriter, _ *http.Request) {
	// ===============================
	// the page and the CLI both read this shape, so the list stays wrapped in
	// an object that can grow other fields later
	writeJSON(w, http.StatusOK, map[string]any{"providers": h.statuses()})
}

// =============================================================================
//  statuses - the sign-in state of every registered provider
// =============================================================================

// statuses collects the sign-in state of every registered provider.
func (h *Handler) statuses() []provider.AuthStatus {
	// ===============================
	// an empty slice rather than nil, so the JSON is [] and never null
	out := []provider.AuthStatus{}

	// ===============================
	// each provider is asked about itself; a provider that needs no sign-in
	// still reports, so the page can say so
	for _, p := range h.Registry.Providers() {
		out = append(out, provider.Status(p))
	}

	// ===============================
	// return the value
	return out
}
