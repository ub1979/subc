package sse

import (
	"errors"
	"io"
	"strings"
	"testing"
)

func TestReaderParsesEvents(t *testing.T) {
	in := "event: ping\ndata: {\"a\":1}\n\n" +
		": keep-alive comment\n\n" +
		"data: line one\ndata: line two\n\n" +
		"id: 7\ndata: with id\n\n"

	r := NewReader(strings.NewReader(in), 0)

	got, err := r.Next()
	if err != nil {
		t.Fatalf("first event: %v", err)
	}
	if got.Type != "ping" || got.Data != `{"a":1}` {
		t.Fatalf("first event = %+v", got)
	}

	got, err = r.Next()
	if err != nil {
		t.Fatalf("second event: %v", err)
	}
	if got.Data != "line one\nline two" {
		t.Fatalf("multi-line data = %q", got.Data)
	}

	got, err = r.Next()
	if err != nil {
		t.Fatalf("third event: %v", err)
	}
	if got.ID != "7" || got.Data != "with id" {
		t.Fatalf("third event = %+v", got)
	}

	if _, err := r.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}
}

// A stream that ends without a trailing blank line must still dispatch its
// last event; upstreams do this when a connection closes cleanly mid-frame.
func TestReaderDispatchesUnterminatedTail(t *testing.T) {
	r := NewReader(strings.NewReader("data: tail"), 0)
	got, err := r.Next()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Data != "tail" {
		t.Fatalf("data = %q", got.Data)
	}
	if _, err := r.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}
}

func TestReaderHandlesCRLF(t *testing.T) {
	r := NewReader(strings.NewReader("event: x\r\ndata: y\r\n\r\n"), 0)
	got, err := r.Next()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Type != "x" || got.Data != "y" {
		t.Fatalf("event = %+v", got)
	}
}
