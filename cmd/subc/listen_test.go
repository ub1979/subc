// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : cmd/subc/listen_test.go
// Purpose       : Exercises port binding with and without the fallback
// =============================================================================

package main

import (
	// ===============================
	// standard library
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// busy holds a port for the duration of a test
func busy(t *testing.T) (net.Listener, string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	return ln, ln.Addr().String()
}

func TestListenFreePortIsUsedAsRequested(t *testing.T) {
	probe, addr := busy(t)
	probe.Close() // free again

	ln, err := listenWithFallback(addr, true)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if ln.Addr().String() != addr {
		t.Errorf("got %s, want the requested %s", ln.Addr(), addr)
	}
}

func TestListenBusyPortFailsWhenNamedExplicitly(t *testing.T) {
	_, addr := busy(t)
	// ===============================
	// a port the user typed must never be silently replaced
	if ln, err := listenWithFallback(addr, false); err == nil {
		ln.Close()
		t.Fatal("expected an error for a busy port without auto")
	}
}

func TestListenBusyPortMovesWhenAuto(t *testing.T) {
	_, addr := busy(t)
	ln, err := listenWithFallback(addr, true)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if ln.Addr().String() == addr {
		t.Fatal("bound the busy address?")
	}
	host, _, _ := net.SplitHostPort(addr)
	if got, _, _ := net.SplitHostPort(ln.Addr().String()); got != host {
		t.Errorf("host changed from %s to %s", host, got)
	}
}

func TestListenBadAddressStillErrorsWhenAuto(t *testing.T) {
	if ln, err := listenWithFallback("not-an-address", true); err == nil {
		ln.Close()
		t.Fatal("malformed address should fail")
	}
}

func TestWriteAddrFile(t *testing.T) {
	if err := writeAddrFile("", "x"); err != nil {
		t.Fatalf("empty path must be a no-op: %v", err)
	}
	p := filepath.Join(t.TempDir(), "addr")
	if err := writeAddrFile(p, "127.0.0.1:11435"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); strings.TrimSpace(string(b)) != "127.0.0.1:11435" {
		t.Errorf("file = %q", b)
	}
	if err := writeAddrFile(filepath.Join(t.TempDir(), "no", "dir", "f"), "x"); err == nil {
		t.Error("unwritable path should error")
	}
}
