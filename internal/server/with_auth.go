// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/server/with_auth.go
// Purpose       : The middleware that requires the configured api_key
// =============================================================================

package server

import (
	// ===============================
	// standard library
	"encoding/json"
	"net/http"
	"strings"
)

// =============================================================================
//  withAuth - gates every request on the configured key, when there is one
// =============================================================================

// withAuth enforces a bearer key when one is configured. The comparison is a
// plain one: this is a loopback service and the key exists to stop other local
// processes and web pages, not to resist an attacker who can time requests.
func withAuth(key string, next http.Handler) http.Handler {
	// ===============================
	// no key configured means a loopback-only server the user has decided to
	// leave open, so the wrapper is not added at all
	if key == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// ===============================
		// a preflight carries no credentials by definition, /health must stay
		// probeable by a start script that has no key, and the help page is
		// static text that a browser has to be able to load before anyone can
		// type a key into it
		if r.Method == http.MethodOptions || r.URL.Path == "/health" || isHelpPage(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}

		// ================================================
		// the key may arrive in any of the three places a client of one of the
		// three wire formats would naturally put it
		// ===============================
		// the OpenAI-style bearer header
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		// ===============================
		// the Anthropic-style header, which clients send instead
		if got == "" {
			got = r.Header.Get("x-api-key")
		}
		if got == "" {
			// The sign-in page is opened in a browser, which cannot set a
			// header, so the key may also be given in the query string.
			got = r.URL.Query().Get("key")
		}

		// ================================================
		// a wrong or missing key is answered in the shape clients already
		// parse, so the failure is legible to them rather than a bare 401
		if got != key {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]any{
					"message": "missing or invalid API key",
					"type":    "authentication_error",
				},
			})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// =============================================================================
//  isHelpPage - the one page served without a key
// =============================================================================

func isHelpPage(path string) bool { return path == "/help" || path == "/help/" }
