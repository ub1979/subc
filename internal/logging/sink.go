// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/logging/sink.go
// Purpose       : choosing the destination the server writes its logs to
// =============================================================================

// Package logging provides the server's log destination: the console, a file,
// or both, with size-based rotation so an unattended server cannot fill the
// disk.
package logging

// ===============================
// standard library
import (
	"io"
)

// =============================================================================
//  Sink - builds the writer the server logs to
// =============================================================================

// Sink builds the writer the server logs to.
//
// A file path yields console + file, so a foreground run still shows output
// while a backgrounded one leaves a trail. If the file cannot be opened the
// server keeps running on the console alone and says why — losing logs is bad,
// but refusing to start because of it is worse.
func Sink(path string, maxBytes int64, keep int, console io.Writer) (io.Writer, func() error, error) {
	// ===============================
	// no file was configured, so the console is the whole destination and the
	// caller has nothing to close afterwards
	if path == "" {
		return console, func() error { return nil }, nil
	}

	// ===============================
	// an unusable log path is reported but never fatal: the caller still
	// receives a working writer and can decide how loudly to complain
	rf, err := OpenRotating(path, maxBytes, keep)
	if err != nil {
		return console, func() error { return nil }, err
	}

	// ===============================
	// a nil console means the process has nowhere to print, which leaves the
	// file as the only destination
	if console == nil {
		return rf, rf.Close, nil
	}

	// ===============================
	// both at once: the operator watching the terminal now, and the file that
	// outlives the run
	return io.MultiWriter(console, rf), rf.Close, nil
}
