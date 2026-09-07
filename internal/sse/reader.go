// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/sse/reader.go
// Purpose       : incremental parsing of an upstream Server-Sent Events stream
// =============================================================================

package sse

// ===============================
// standard library
import (
	"bufio"
	"io"
	"strings"
)

// =============================================================================
//  Reader - pulls dispatched events out of an upstream byte stream
// =============================================================================

// Reader parses an SSE byte stream incrementally.
type Reader struct {
	// ================================================
	// line splitting and the single-field size cap both live in the
	// scanner, so it is configured once and afterwards only driven
	sc *bufio.Scanner

	// ================================================
	// reserved for a sticky parse error; Next reports the scanner's own
	// error directly, so nothing assigns this yet
	err error
}

// =============================================================================
//  NewReader - wraps a stream and fixes the largest field it will accept
// =============================================================================

// NewReader wraps r. maxLine caps a single field's length; pass 0 for a 1 MiB
// default, which comfortably fits the largest tool-call argument chunks
// providers emit.
func NewReader(r io.Reader, maxLine int) *Reader {
	// ===============================
	// 0 means the caller has no opinion; taking it literally would cap every
	// line at nothing, so the documented default stands in
	if maxLine <= 0 {
		maxLine = 1 << 20
	}

	// ===============================
	// start small and grow on demand, so an ordinary token stream costs
	// 8 KiB while an outsized tool-call chunk still fits
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 8192), maxLine)

	// ===============================
	// the caller drives the parse one frame at a time through Next
	return &Reader{sc: sc}
}

// =============================================================================
//  Next - the next dispatched event, or io.EOF once the stream is spent
// =============================================================================

// Next returns the next dispatched event. It returns io.EOF when the stream
// ends cleanly.
func (r *Reader) Next() (Event, error) {
	// ================================================
	// A frame is assembled field by field and only becomes an event when a
	// blank line dispatches it, so the parts are held aside until then.
	var ev Event
	var data []string
	sawField := false

	// ================================================
	// read lines until a blank line dispatches a frame, or the stream ends
	for r.sc.Scan() {
		// ===============================
		// the spec allows CRLF framing, and a stray \r would otherwise be
		// carried into the field value
		line := r.sc.Text()
		line = strings.TrimSuffix(line, "\r")

		// ===============================
		// a blank line is the dispatch signal for whatever was collected
		if line == "" {
			// ===============================
			// leading blank lines are just padding, not an empty event
			if !sawField {
				continue
			}

			// ===============================
			// repeated data: lines are one payload, newline-joined
			ev.Data = strings.Join(data, "\n")
			return ev, nil
		}

		// ===============================
		// a leading colon marks a comment / keep-alive, which carries no
		// field and must not disturb the frame being built
		if strings.HasPrefix(line, ":") {
			continue
		}

		// ===============================
		// the wire form is "field: value"; a line with no colon at all is a
		// field name standing on its own with an empty value
		field, value, found := strings.Cut(line, ":")
		if !found {
			field, value = line, ""
		}

		// ===============================
		// one optional space after the colon belongs to the framing rather
		// than to the value, so it is not part of the payload
		value = strings.TrimPrefix(value, " ")

		// ================================================
		// route the field onto the frame; an unrecognised field falls
		// through untouched, which is what the spec asks of a consumer
		switch field {
		case "event":
			// ===============================
			// names the frame so an adapter can tell a content delta from a
			// completion signal
			ev.Type = value
			sawField = true
		case "data":
			// ===============================
			// payload lines accumulate in order; the join is deferred to
			// dispatch so a multi-line frame stays a single value
			data = append(data, value)
			sawField = true
		case "id":
			// ===============================
			// handed straight to the caller; nothing here acts on it
			ev.ID = value
			sawField = true
		case "retry":
			// ===============================
			// ignored: we do not auto-reconnect mid-turn
		}
	}

	// ===============================
	// a scanner failure is a broken transport rather than an end of stream,
	// so it must not be dressed up as a clean finish
	if err := r.sc.Err(); err != nil {
		return Event{}, err
	}

	// ===============================
	// Stream ended without a trailing blank line; dispatch what we have.
	if sawField {
		ev.Data = strings.Join(data, "\n")
		return ev, nil
	}

	// ===============================
	// no field was ever seen, so the upstream simply finished
	return Event{}, io.EOF
}
