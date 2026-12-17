// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : cmd/subc/listen.go
// Purpose       : Binding the server's port, moving to a free one when asked to
// =============================================================================

package main

import (
	// ===============================
	// standard library
	"fmt"
	"net"
	"os"
	"strconv"
)

// =============================================================================
//  autoPortAttempts - how many consecutive ports are tried before giving up
//  on staying near the requested one
// =============================================================================

// ===============================
// far enough to step over a handful of other local servers, close enough that
// the port stays guessable
const autoPortAttempts = 50

// =============================================================================
//  listenWithFallback - binds addr, or with auto set, the nearest free port
// =============================================================================

// listenWithFallback returns a bound listener and the address it really got.
// With auto false it is plain net.Listen: a busy port is an error, because the
// caller named that port on purpose. With auto true a busy port moves the
// search upward, then to any free port the OS offers.
func listenWithFallback(addr string, auto bool) (net.Listener, error) {
	// ===============================
	// the requested address first, whatever the mode
	ln, firstErr := net.Listen("tcp", addr)
	if firstErr == nil || !auto {
		return ln, firstErr
	}

	// ===============================
	// a malformed address cannot be fixed by trying another port
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, firstErr
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return nil, firstErr
	}

	// ================================================
	// walking upward keeps the result predictable: 11434 busy means 11435
	for i := 1; i <= autoPortAttempts && port+i <= 65535; i++ {
		ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port+i)))
		if err == nil {
			return ln, nil
		}
	}

	// ================================================
	// a crowded neighbourhood still should not stop the server, so the OS is
	// asked for anything free
	ln, err = net.Listen("tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		return nil, firstErr
	}
	return ln, nil
}

// =============================================================================
//  writeAddrFile - tells the start, stop and status scripts where we ended up
// =============================================================================

// writeAddrFile records host:port so a script that did not choose the port can
// still probe it. An empty path means nobody asked, which is not an error.
func writeAddrFile(path, addr string) error {
	if path == "" {
		return nil
	}
	if err := os.WriteFile(path, []byte(addr+"\n"), 0o644); err != nil {
		return fmt.Errorf("writing address file: %w", err)
	}
	return nil
}
