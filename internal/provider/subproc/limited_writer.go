// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/subproc/limited_writer.go
// Purpose       : Caps how much of a CLI's stderr is kept for an error message
// =============================================================================

package subproc

import (
	// ===============================
	// standard library
	"io"
)

// =============================================================================
//  limitedWriter - accepts everything, but only keeps the first N bytes
// =============================================================================

type limitedWriter struct {
	// ================================================
	// the budget is spent as bytes are kept, so the wrapped writer never sees
	// more than it was sized for
	w         io.Writer
	remaining int
}

// =============================================================================
//  Write - stores what still fits and quietly discards the rest
// =============================================================================

func (l *limitedWriter) Write(p []byte) (int, error) {
	// ===============================
	// reporting a short write would make the process treat a full buffer as a
	// pipe error and abandon the run, so the budget being spent is invisible
	// to the writer
	total := len(p)
	if l.remaining <= 0 {
		return total, nil
	}

	// ===============================
	// the tail of an over-long chunk is dropped, because the head of stderr
	// is the part that names the actual failure
	if len(p) > l.remaining {
		p = p[:l.remaining]
	}
	n, err := l.w.Write(p)
	l.remaining -= n

	// ===============================
	// the caller's length, not the truncated one: p was shortened above, and
	// returning that would be the short write this type exists to prevent
	return total, err
}
