// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/server/with_timeout.go
// Purpose       : The middleware that bounds a turn without buffering its body
// =============================================================================

package server

import (
	// ===============================
	// standard library
	"context"
	"net/http"
	"time"
)

// =============================================================================
//  withTimeout - cancels a turn that runs past the configured limit
// =============================================================================

// withTimeout bounds a request. It uses the request context rather than
// http.TimeoutHandler, which buffers the whole response and would defeat
// streaming entirely.
func withTimeout(d time.Duration, next http.Handler) http.Handler {
	// ===============================
	// zero is the documented default, because a long agentic turn is a normal
	// use of this server rather than a stuck request
	if d <= 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// ===============================
		// the deadline travels on the context, so the provider abandons the
		// upstream call while whatever has already streamed still stands
		ctx, cancel := context.WithTimeout(r.Context(), d)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
