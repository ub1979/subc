// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/server/with_recovery.go
// Purpose       : The middleware that turns a panicking handler into a 500
// =============================================================================

package server

import (
	// ===============================
	// standard library
	"log"
	"net/http"
)

// =============================================================================
//  withRecovery - turns a panic in a handler into a logged 500
// =============================================================================

func withRecovery(logger *log.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			// ===============================
			// the outermost wrapper, so a panic anywhere below it costs one
			// request rather than the whole process and every other turn in
			// flight
			if rec := recover(); rec != nil {
				// ===============================
				// the path is logged with the panic, because that is what
				// makes the crash reproducible afterwards
				logger.Printf("panic serving %s %s: %v", r.Method, r.URL.Path, rec)
				// The response may already be streaming, in which case there is
				// nothing left to say; WriteHeader on a written response is a
				// no-op with a log line, which is acceptable here.
				w.WriteHeader(http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}
