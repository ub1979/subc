// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/sse/reader_test.go
// Purpose       : tests for the Server-Sent Events reader
// =============================================================================

package sse

// ===============================
// standard library
import (
	"errors"
	"io"
	"strings"
	"testing"
)

// =============================================================================
//  TestReaderParsesEvents - the frame shapes providers actually send
// =============================================================================

func TestReaderParsesEvents(t *testing.T) {
	// ===============================
	// One named frame, a keep-alive comment, a payload split over two data:
	// lines, and a frame carrying an id — every shape the adapters meet.
	in := "event: ping\ndata: {\"a\":1}\n\n" +
		": keep-alive comment\n\n" +
		"data: line one\ndata: line two\n\n" +
		"id: 7\ndata: with id\n\n"

	// ===============================
	// 0 asks for the default field cap, which is what production runs with
	r := NewReader(strings.NewReader(in), 0)

	// ===============================
	// a named frame keeps both its name and its payload
	got, err := r.Next()
	if err != nil {
		t.Fatalf("first event: %v", err)
	}
	if got.Type != "ping" || got.Data != `{"a":1}` {
		t.Fatalf("first event = %+v", got)
	}

	// ===============================
	// the keep-alive must be skipped entirely, so the next read is the
	// multi-line frame with its data: lines rejoined
	got, err = r.Next()
	if err != nil {
		t.Fatalf("second event: %v", err)
	}
	if got.Data != "line one\nline two" {
		t.Fatalf("multi-line data = %q", got.Data)
	}

	// ===============================
	// an id: field rides along with the payload rather than replacing it
	got, err = r.Next()
	if err != nil {
		t.Fatalf("third event: %v", err)
	}
	if got.ID != "7" || got.Data != "with id" {
		t.Fatalf("third event = %+v", got)
	}

	// ===============================
	// the input is spent, which must read as a clean end rather than an error
	if _, err := r.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}
}

// =============================================================================
//  TestReaderDispatchesUnterminatedTail - a frame cut off by a clean close
// =============================================================================

// A stream that ends without a trailing blank line must still dispatch its
// last event; upstreams do this when a connection closes cleanly mid-frame.
func TestReaderDispatchesUnterminatedTail(t *testing.T) {
	// ===============================
	// no blank line ever arrives, so only the end of input can dispatch this
	r := NewReader(strings.NewReader("data: tail"), 0)
	got, err := r.Next()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Data != "tail" {
		t.Fatalf("data = %q", got.Data)
	}

	// ===============================
	// the tail is dispatched once and once only; a second read is the end
	if _, err := r.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}
}

// =============================================================================
//  TestReaderHandlesCRLF - CRLF framing must not leak into field values
// =============================================================================

func TestReaderHandlesCRLF(t *testing.T) {
	// ===============================
	// a \r left in place would make the type "x\r" and never match a case
	r := NewReader(strings.NewReader("event: x\r\ndata: y\r\n\r\n"), 0)
	got, err := r.Next()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Type != "x" || got.Data != "y" {
		t.Fatalf("event = %+v", got)
	}
}
