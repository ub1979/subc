// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/server/with_logging.go
// Purpose       : The middleware that logs one line per served request
// =============================================================================

package server

import (
	// ===============================
	// standard library
	"log"
	"net/http"
	"time"
)

// =============================================================================
//  withLogging - records method, path, status and duration for real traffic
// =============================================================================

func withLogging(logger *log.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// ===============================
		// the probe endpoints are polled by start scripts and Ollama clients,
		// and logging them would bury the requests that carry actual work
		if r.URL.Path == "/health" || r.URL.Path == "/" {
			next.ServeHTTP(w, r)
			return
		}

		// ================================================
		// the wrapper is what lets the line report the status; it forwards
		// Flush so wrapping does not break streaming
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)

		// ================================================
		// one line after the fact, rounded to milliseconds because nothing
		// here is decided on microseconds
		logger.Printf("%s %s %d %s", r.Method, r.URL.Path, rec.status, time.Since(start).Round(time.Millisecond))
	})
}
