// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/server/status_recorder.go
// Purpose       : The response wrapper that remembers the status code
// =============================================================================

package server

import (
	// ===============================
	// standard library
	"net/http"
)

// =============================================================================
//  statusRecorder - a ResponseWriter that keeps the code it passed on
// =============================================================================

type statusRecorder struct {
	// ================================================
	// the real writer; everything not overridden below goes straight to it
	http.ResponseWriter
	// ================================================
	// the code the log line reports
	status int
	// ================================================
	// only the first write decides the status, since a handler may write many
	// times over the life of a streamed answer
	wrote bool
}

// =============================================================================
//  statusRecorder.WriteHeader - notes the code on its way through
// =============================================================================

func (s *statusRecorder) WriteHeader(code int) {
	// ===============================
	// a second WriteHeader is ignored by net/http, so the first one is the
	// code the client actually saw
	if !s.wrote {
		s.status, s.wrote = code, true
	}
	s.ResponseWriter.WriteHeader(code)
}

// =============================================================================
//  statusRecorder.Write - covers the handler that never sets a code at all
// =============================================================================

func (s *statusRecorder) Write(b []byte) (int, error) {
	// ===============================
	// writing without a WriteHeader means net/http sends 200, so the log must
	// record that rather than a zero
	if !s.wrote {
		s.status, s.wrote = http.StatusOK, true
	}
	return s.ResponseWriter.Write(b)
}

// =============================================================================
//  statusRecorder.Flush - keeps streaming alive through the wrapper
// =============================================================================

// Flush must be forwarded or streaming stops working the moment logging is on.
func (s *statusRecorder) Flush() {
	// ===============================
	// wrapping hides the underlying Flusher, and a surface that cannot flush
	// holds every SSE frame until the turn ends
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
