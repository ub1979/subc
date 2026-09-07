// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/sse/writer.go
// Purpose       : emitting Server-Sent Events to an HTTP client as they happen
// =============================================================================

package sse

// ===============================
// standard library
import (
	"bytes"
	"fmt"
	"io"
	"net/http"
)

// =============================================================================
//  Writer - streams events to one HTTP client, flushing each frame
// =============================================================================

// Writer emits SSE to an HTTP client, flushing after every event so that
// tokens reach the caller as they are produced rather than at buffer
// boundaries.
type Writer struct {
	// ================================================
	// the destination is held as a plain io.Writer, which keeps framing
	// separate from the flushing concern below
	w io.Writer

	// ================================================
	// held from construction because a ResponseWriter that cannot flush is
	// refused there rather than discovered mid-stream
	flusher http.Flusher

	// ================================================
	// one frame is assembled here and handed over in a single Write, so a
	// client never sees half an event
	buf bytes.Buffer
}

// =============================================================================
//  NewWriter - opens a response for streaming and sends the SSE headers
// =============================================================================

// NewWriter prepares w for streaming and writes the SSE response headers.
// It returns an error if the ResponseWriter cannot flush, since unflushed SSE
// is indistinguishable from a hung server.
func NewWriter(w http.ResponseWriter) (*Writer, error) {
	// ===============================
	// without a flusher every event would sit in the response buffer, so
	// refuse now rather than leave the client waiting on a dead stream
	f, ok := w.(http.Flusher)
	if !ok {
		return nil, fmt.Errorf("response writer does not support flushing")
	}

	// ================================================
	// the headers that keep a stream live end to end: the media type SSE
	// clients require, and caching turned off everywhere it could bite
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache, no-store, must-revalidate")
	h.Set("Connection", "keep-alive")

	// ===============================
	// Defeat proxy buffering, which otherwise defers the whole stream.
	h.Set("X-Accel-Buffering", "no")

	// ===============================
	// sending the header straight away tells the client the stream is open,
	// before the first token exists
	w.WriteHeader(http.StatusOK)
	f.Flush()

	// ===============================
	// the writer owns nothing to close; the response lifetime is the caller's
	return &Writer{w: w, flusher: f}, nil
}

// =============================================================================
//  Send - writes one event and pushes it out to the client immediately
// =============================================================================

// Send writes one event. An empty eventType emits an unnamed event, which is
// what the OpenAI and Ollama wire formats use.
func (w *Writer) Send(eventType string, data []byte) error {
	// ===============================
	// the buffer is reused across events, so it starts every frame empty
	w.buf.Reset()

	// ===============================
	// an unnamed event is legal and is what OpenAI and Ollama expect, so the
	// field only appears when the caller actually named the frame
	if eventType != "" {
		w.buf.WriteString("event: ")
		w.buf.WriteString(eventType)
		w.buf.WriteByte('\n')
	}

	// ===============================
	// Multi-line payloads must repeat the data: prefix per line.
	for _, line := range bytes.Split(data, []byte("\n")) {
		w.buf.WriteString("data: ")
		w.buf.Write(line)
		w.buf.WriteByte('\n')
	}

	// ===============================
	// the terminating blank line is what dispatches the frame at the client;
	// without it the event is never delivered
	w.buf.WriteByte('\n')

	// ===============================
	// a single write keeps the frame intact on the wire
	if _, err := w.w.Write(w.buf.Bytes()); err != nil {
		return err
	}

	// ===============================
	// flushing here is the whole point: the token reaches the caller now
	// rather than at a buffer boundary
	w.flusher.Flush()
	return nil
}

// =============================================================================
//  Comment - sends a keep-alive frame that clients discard
// =============================================================================

// Comment sends a keep-alive that clients ignore.
func (w *Writer) Comment(text string) error {
	// ===============================
	// a colon-led line means nothing to the client but stops idle proxies
	// and load balancers from tearing the connection down
	if _, err := fmt.Fprintf(w.w, ": %s\n\n", text); err != nil {
		return err
	}

	// ===============================
	// a keep-alive sitting in a buffer keeps nothing alive
	w.flusher.Flush()
	return nil
}
