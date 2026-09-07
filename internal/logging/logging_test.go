// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/logging/logging_test.go
// Purpose       : behavioural tests for the logging package
// =============================================================================

package logging

// ===============================
// standard library
import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// =============================================================================
//  TestRotationKeepsGenerations - retention must bound, not accumulate
// =============================================================================

func TestRotationKeepsGenerations(t *testing.T) {
	// ===============================
	// a throwaway directory keeps the generations from colliding with a real
	// log or with another test
	dir := t.TempDir()
	path := filepath.Join(dir, "subc.log")

	// ===============================
	// A tiny cap so each write rotates, keeping two older generations.
	rf, err := OpenRotating(path, 16, 2)
	if err != nil {
		t.Fatalf("OpenRotating: %v", err)
	}
	defer rf.Close()

	// ===============================
	// four records against a two-generation limit is one more than can be
	// kept, which is what makes the drop observable
	for _, line := range []string{"first-generation\n", "second-generation\n", "third-generation\n", "fourth-generation\n"} {
		if _, err := rf.Write([]byte(line)); err != nil {
			t.Fatalf("Write: %v", err)
		}
	}

	// ===============================
	// Current file holds the newest line.
	if got := readFile(t, path); !strings.Contains(got, "fourth") {
		t.Errorf("current log = %q", got)
	}

	// ===============================
	// the generations run oldest-last, so .1 is the record just displaced
	// and .2 the one displaced before it
	if got := readFile(t, path+".1"); !strings.Contains(got, "third") {
		t.Errorf("generation 1 = %q", got)
	}
	if got := readFile(t, path+".2"); !strings.Contains(got, "second") {
		t.Errorf("generation 2 = %q", got)
	}

	// ===============================
	// Keep is 2, so the oldest must have been dropped rather than accumulating.
	if _, err := os.Stat(path + ".3"); !os.IsNotExist(err) {
		t.Error("a third generation survived despite Keep=2")
	}
}

// =============================================================================
//  TestReopenAppends - a restart must not destroy the previous run's log
// =============================================================================

// Reopening must append rather than truncate: a restart should not erase the
// evidence of why the last run stopped.
func TestReopenAppends(t *testing.T) {
	// ===============================
	// a cap far larger than the two records keeps rotation out of the way,
	// so only the open mode is under test here
	path := filepath.Join(t.TempDir(), "subc.log")

	// ===============================
	// the first run writes and shuts down cleanly
	rf, err := OpenRotating(path, 1<<20, 3)
	if err != nil {
		t.Fatal(err)
	}
	rf.Write([]byte("before restart\n"))
	rf.Close()

	// ===============================
	// the second run stands in for a restart against the same path
	rf2, err := OpenRotating(path, 1<<20, 3)
	if err != nil {
		t.Fatal(err)
	}
	rf2.Write([]byte("after restart\n"))
	rf2.Close()

	// ===============================
	// both records surviving is what proves the file was appended to
	got := readFile(t, path)
	if !strings.Contains(got, "before restart") || !strings.Contains(got, "after restart") {
		t.Fatalf("log = %q", got)
	}
}

// =============================================================================
//  TestSinkWritesToBoth - a log file must not cost the operator the console
// =============================================================================

// A file destination must not silence the console: a foreground run still has
// to show what it is doing.
func TestSinkWritesToBoth(t *testing.T) {
	// ===============================
	// a buffer stands in for the terminal so what reached it can be read back
	path := filepath.Join(t.TempDir(), "subc.log")
	var console bytes.Buffer

	// ===============================
	// a path plus a console is the configuration a normal foreground run has
	w, closeFn, err := Sink(path, 1<<20, 3, &console)
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte("hello\n"))
	closeFn()

	// ===============================
	// one record has to land in both places, not be shared out between them
	if !strings.Contains(console.String(), "hello") {
		t.Error("console did not receive the line")
	}
	if !strings.Contains(readFile(t, path), "hello") {
		t.Error("file did not receive the line")
	}
}

// =============================================================================
//  TestSinkFallsBackWhenFileUnavailable - a bad log path must not stop boot
// =============================================================================

// An unwritable log path must degrade to console logging with an error, not
// stop the server from starting.
func TestSinkFallsBackWhenFileUnavailable(t *testing.T) {
	// ===============================
	// A path under a regular file cannot be created.
	dir := t.TempDir()
	blocker := filepath.Join(dir, "notadir")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	// ===============================
	// the failure is expected here; what matters is what comes back with it
	var console bytes.Buffer
	w, closeFn, err := Sink(filepath.Join(blocker, "subc.log"), 1<<20, 3, &console)
	defer closeFn()

	// ===============================
	// silence would leave the operator guessing why nothing is being logged
	if err == nil {
		t.Fatal("expected an error describing the unusable log path")
	}

	// ===============================
	// the fallback writer is the whole point: the server keeps logging to the
	// console rather than losing its output along with the file
	if w == nil {
		t.Fatal("no writer was returned; the server would have no logging at all")
	}
	w.Write([]byte("still logging\n"))
	if !strings.Contains(console.String(), "still logging") {
		t.Error("fallback writer did not reach the console")
	}
}

// =============================================================================
//  readFile - reads a log generation back, failing the test if it cannot
// =============================================================================

func readFile(t *testing.T, path string) string {
	// ===============================
	// marking this a helper keeps failure reports pointing at the assertion
	// that called it rather than at this line
	t.Helper()

	// ===============================
	// a log the test cannot read means the test itself is broken, so it
	// stops here rather than reporting a misleading content mismatch
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return string(b)
}
