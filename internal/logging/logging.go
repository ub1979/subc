// Package logging provides the server's log destination: the console, a file,
// or both, with size-based rotation so an unattended server cannot fill the
// disk.
package logging

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
)

// Defaults for rotation. A 10 MB file holds a lot of request lines, and three
// generations is enough to see what led up to a failure without hoarding.
const (
	DefaultMaxBytes = 10 << 20
	DefaultKeep     = 3
)

// RotatingFile is an io.Writer that rolls its file over once it passes
// MaxBytes, keeping Keep older generations as .1, .2, ... It is safe for
// concurrent use.
type RotatingFile struct {
	Path     string
	MaxBytes int64
	Keep     int

	mu   sync.Mutex
	f    *os.File
	size int64
}

// OpenRotating opens (or creates) the log file, creating its directory.
func OpenRotating(path string, maxBytes int64, keep int) (*RotatingFile, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	if keep < 0 {
		keep = DefaultKeep
	}
	r := &RotatingFile{Path: path, MaxBytes: maxBytes, Keep: keep}
	if err := r.open(); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *RotatingFile) open() error {
	if dir := filepath.Dir(r.Path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("creating log directory %s: %w", dir, err)
		}
	}
	f, err := os.OpenFile(r.Path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("opening log file %s: %w", r.Path, err)
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	r.f, r.size = f, info.Size()
	return nil
}

func (r *RotatingFile) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.f == nil {
		return 0, os.ErrClosed
	}
	// Rotate before writing, so a single record is never split across files.
	if r.size+int64(len(p)) > r.MaxBytes && r.size > 0 {
		if err := r.rotate(); err != nil {
			// Losing rotation is not worth losing the log line; keep writing.
			fmt.Fprintf(os.Stderr, "log rotation failed: %v\n", err)
		}
	}
	n, err := r.f.Write(p)
	r.size += int64(n)
	return n, err
}

// rotate closes the current file, shifts the generations along, and reopens.
func (r *RotatingFile) rotate() error {
	if err := r.f.Close(); err != nil {
		return err
	}
	// Drop the oldest, then shift each remaining one down a slot.
	if r.Keep > 0 {
		_ = os.Remove(fmt.Sprintf("%s.%d", r.Path, r.Keep))
		for i := r.Keep - 1; i >= 1; i-- {
			_ = os.Rename(fmt.Sprintf("%s.%d", r.Path, i), fmt.Sprintf("%s.%d", r.Path, i+1))
		}
		if err := os.Rename(r.Path, r.Path+".1"); err != nil && !os.IsNotExist(err) {
			// Reopen anyway so logging continues.
			_ = r.open()
			return err
		}
	} else {
		_ = os.Remove(r.Path)
	}
	r.size = 0
	return r.open()
}

func (r *RotatingFile) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f == nil {
		return nil
	}
	err := r.f.Close()
	r.f = nil
	return err
}

// Sink builds the writer the server logs to.
//
// A file path yields console + file, so a foreground run still shows output
// while a backgrounded one leaves a trail. If the file cannot be opened the
// server keeps running on the console alone and says why — losing logs is bad,
// but refusing to start because of it is worse.
func Sink(path string, maxBytes int64, keep int, console io.Writer) (io.Writer, func() error, error) {
	if path == "" {
		return console, func() error { return nil }, nil
	}
	rf, err := OpenRotating(path, maxBytes, keep)
	if err != nil {
		return console, func() error { return nil }, err
	}
	if console == nil {
		return rf, rf.Close, nil
	}
	return io.MultiWriter(console, rf), rf.Close, nil
}
