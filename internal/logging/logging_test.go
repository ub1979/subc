package logging

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRotationKeepsGenerations(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "subc.log")

	// A tiny cap so each write rotates, keeping two older generations.
	rf, err := OpenRotating(path, 16, 2)
	if err != nil {
		t.Fatalf("OpenRotating: %v", err)
	}
	defer rf.Close()

	for _, line := range []string{"first-generation\n", "second-generation\n", "third-generation\n", "fourth-generation\n"} {
		if _, err := rf.Write([]byte(line)); err != nil {
			t.Fatalf("Write: %v", err)
		}
	}

	// Current file holds the newest line.
	if got := readFile(t, path); !strings.Contains(got, "fourth") {
		t.Errorf("current log = %q", got)
	}
	if got := readFile(t, path+".1"); !strings.Contains(got, "third") {
		t.Errorf("generation 1 = %q", got)
	}
	if got := readFile(t, path+".2"); !strings.Contains(got, "second") {
		t.Errorf("generation 2 = %q", got)
	}
	// Keep is 2, so the oldest must have been dropped rather than accumulating.
	if _, err := os.Stat(path + ".3"); !os.IsNotExist(err) {
		t.Error("a third generation survived despite Keep=2")
	}
}

// Reopening must append rather than truncate: a restart should not erase the
// evidence of why the last run stopped.
func TestReopenAppends(t *testing.T) {
	path := filepath.Join(t.TempDir(), "subc.log")

	rf, err := OpenRotating(path, 1<<20, 3)
	if err != nil {
		t.Fatal(err)
	}
	rf.Write([]byte("before restart\n"))
	rf.Close()

	rf2, err := OpenRotating(path, 1<<20, 3)
	if err != nil {
		t.Fatal(err)
	}
	rf2.Write([]byte("after restart\n"))
	rf2.Close()

	got := readFile(t, path)
	if !strings.Contains(got, "before restart") || !strings.Contains(got, "after restart") {
		t.Fatalf("log = %q", got)
	}
}

// A file destination must not silence the console: a foreground run still has
// to show what it is doing.
func TestSinkWritesToBoth(t *testing.T) {
	path := filepath.Join(t.TempDir(), "subc.log")
	var console bytes.Buffer

	w, closeFn, err := Sink(path, 1<<20, 3, &console)
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte("hello\n"))
	closeFn()

	if !strings.Contains(console.String(), "hello") {
		t.Error("console did not receive the line")
	}
	if !strings.Contains(readFile(t, path), "hello") {
		t.Error("file did not receive the line")
	}
}

// An unwritable log path must degrade to console logging with an error, not
// stop the server from starting.
func TestSinkFallsBackWhenFileUnavailable(t *testing.T) {
	// A path under a regular file cannot be created.
	dir := t.TempDir()
	blocker := filepath.Join(dir, "notadir")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	var console bytes.Buffer
	w, closeFn, err := Sink(filepath.Join(blocker, "subc.log"), 1<<20, 3, &console)
	defer closeFn()

	if err == nil {
		t.Fatal("expected an error describing the unusable log path")
	}
	if w == nil {
		t.Fatal("no writer was returned; the server would have no logging at all")
	}
	w.Write([]byte("still logging\n"))
	if !strings.Contains(console.String(), "still logging") {
		t.Error("fallback writer did not reach the console")
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return string(b)
}
