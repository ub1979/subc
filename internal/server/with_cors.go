// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/server/with_cors.go
// Purpose       : The middleware that lets configured browser origins call in
// =============================================================================

package server

import (
	// ===============================
	// standard library
	"net/http"
)

// =============================================================================
//  withCORS - answers the browser's origin checks for the allowed origins
// =============================================================================

func withCORS(origins []string, next http.Handler) http.Handler {
	// ===============================
	// no origins configured means no browser client is expected, so nothing is
	// advertised to one
	if len(origins) == 0 {
		return next
	}

	// ================================================
	// the allow list is resolved once at start-up rather than per request
	allowAll := false
	allowed := map[string]bool{}
	for _, o := range origins {
		// ===============================
		// "*" is the user asking for any page to be able to call this server
		if o == "*" {
			allowAll = true
		}
		allowed[o] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// ================================================
		// header phase: only a request that carries an origin we accept gets
		// the permission headers back
		origin := r.Header.Get("Origin")
		if origin != "" && (allowAll || allowed[origin]) {
			// ===============================
			// a named origin is echoed back, and Vary tells caches that the
			// answer differs per origin; the wildcard needs neither
			if allowAll {
				w.Header().Set("Access-Control-Allow-Origin", "*")
			} else {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Add("Vary", "Origin")
			}
			// ===============================
			// the headers named here are the ones the three wire formats put
			// their key and version in; a browser drops anything unlisted
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, x-api-key, anthropic-version, anthropic-beta")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
			// ===============================
			// a day of caching, so a chatty browser client does not preflight
			// every single turn
			w.Header().Set("Access-Control-Max-Age", "86400")
		}

		// ================================================
		// a preflight is answered here and never reaches a surface, since it
		// asks about permission rather than for content
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
