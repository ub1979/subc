// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/helpapi/handler.go
// Purpose       : The help page: base URLs, the model list, and an API test box
// =============================================================================

// Package helpapi serves one static page that tells a user how to connect an
// app to this server, lists what it can serve, and lets them send a test
// message. The page holds no data of its own: it asks the server's own
// endpoints, so it can never disagree with what the API really does.
package helpapi

import (
	// ===============================
	// standard library
	"net/http"
)

// =============================================================================
//  Handler - mounts the page
// =============================================================================

// Handler has no fields: the page is static and learns everything in the
// browser, from the same origin it was served from.
type Handler struct{}

// =============================================================================
//  Register - GET /help, with /help/ accepted too
// =============================================================================

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /help", h.page)
	mux.HandleFunc("GET /help/", h.page)
}

// =============================================================================
//  page - writes the HTML
// =============================================================================

func (h *Handler) page(w http.ResponseWriter, r *http.Request) {
	// ===============================
	// no-store because the page is tiny and a stale copy would show an old
	// script after an upgrade
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")

	// ===============================
	// the page loads nothing from elsewhere, and says so to the browser, so a
	// model name containing markup can never become a script
	w.Header().Set("Content-Security-Policy",
		"default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; img-src data:")
	_, _ = w.Write([]byte(pageHTML))
}
