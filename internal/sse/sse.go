// Package sse provides a Server-Sent Events reader and writer shared by the
// provider adapters (which consume upstream SSE) and the API surfaces (which
// produce it).
package sse

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Event is one dispatched SSE message.
type Event struct {
	// Type is the "event:" field, empty for unnamed events.
	Type string
	// Data is the concatenation of all "data:" lines, newline-joined.
	Data string
	// ID is the "id:" field, if any.
	ID string
}

// Reader parses an SSE byte stream incrementally.
type Reader struct {
	sc  *bufio.Scanner
	err error
}

// NewReader wraps r. maxLine caps a single field's length; pass 0 for a 1 MiB
// default, which comfortably fits the largest tool-call argument chunks
// providers emit.
func NewReader(r io.Reader, maxLine int) *Reader {
	if maxLine <= 0 {
		maxLine = 1 << 20
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 8192), maxLine)
	return &Reader{sc: sc}
}

// Next returns the next dispatched event. It returns io.EOF when the stream
// ends cleanly.
func (r *Reader) Next() (Event, error) {
	var ev Event
	var data []string
	sawField := false

	for r.sc.Scan() {
		line := r.sc.Text()
		line = strings.TrimSuffix(line, "\r")

		if line == "" {
			// Blank line dispatches the event — but only if we actually
			// collected something; leading blank lines are just padding.
			if !sawField {
				continue
			}
			ev.Data = strings.Join(data, "\n")
			return ev, nil
		}
		if strings.HasPrefix(line, ":") {
			continue // comment / keep-alive
		}

		field, value, found := strings.Cut(line, ":")
		if !found {
			field, value = line, ""
		}
		value = strings.TrimPrefix(value, " ")

		switch field {
		case "event":
			ev.Type = value
			sawField = true
		case "data":
			data = append(data, value)
			sawField = true
		case "id":
			ev.ID = value
			sawField = true
		case "retry":
			// ignored: we do not auto-reconnect mid-turn
		}
	}

	if err := r.sc.Err(); err != nil {
		return Event{}, err
	}
	// Stream ended without a trailing blank line; dispatch what we have.
	if sawField {
		ev.Data = strings.Join(data, "\n")
		return ev, nil
	}
	return Event{}, io.EOF
}

// Writer emits SSE to an HTTP client, flushing after every event so that
// tokens reach the caller as they are produced rather than at buffer
// boundaries.
type Writer struct {
	w       io.Writer
	flusher http.Flusher
	buf     bytes.Buffer
}

// NewWriter prepares w for streaming and writes the SSE response headers.
// It returns an error if the ResponseWriter cannot flush, since unflushed SSE
// is indistinguishable from a hung server.
func NewWriter(w http.ResponseWriter) (*Writer, error) {
	f, ok := w.(http.Flusher)
	if !ok {
		return nil, fmt.Errorf("response writer does not support flushing")
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache, no-store, must-revalidate")
	h.Set("Connection", "keep-alive")
	// Defeat proxy buffering, which otherwise defers the whole stream.
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	f.Flush()
	return &Writer{w: w, flusher: f}, nil
}

// Send writes one event. An empty eventType emits an unnamed event, which is
// what the OpenAI and Ollama wire formats use.
func (w *Writer) Send(eventType string, data []byte) error {
	w.buf.Reset()
	if eventType != "" {
		w.buf.WriteString("event: ")
		w.buf.WriteString(eventType)
		w.buf.WriteByte('\n')
	}
	// Multi-line payloads must repeat the data: prefix per line.
	for _, line := range bytes.Split(data, []byte("\n")) {
		w.buf.WriteString("data: ")
		w.buf.Write(line)
		w.buf.WriteByte('\n')
	}
	w.buf.WriteByte('\n')
	if _, err := w.w.Write(w.buf.Bytes()); err != nil {
		return err
	}
	w.flusher.Flush()
	return nil
}

// Comment sends a keep-alive that clients ignore.
func (w *Writer) Comment(text string) error {
	if _, err := fmt.Fprintf(w.w, ": %s\n\n", text); err != nil {
		return err
	}
	w.flusher.Flush()
	return nil
}
