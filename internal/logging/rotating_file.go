// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/logging/rotating_file.go
// Purpose       : size-based rotation of the server's log file
// =============================================================================

package logging

// ===============================
// standard library
import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// =============================================================================
//  rotation defaults - what an unconfigured log file falls back to
// =============================================================================

// Defaults for rotation. A 10 MB file holds a lot of request lines, and three
// generations is enough to see what led up to a failure without hoarding.
const (
	DefaultMaxBytes = 10 << 20
	DefaultKeep     = 3
)

// =============================================================================
//  RotatingFile - a size-capped log file that rolls its older generations
// =============================================================================

// RotatingFile is an io.Writer that rolls its file over once it passes
// MaxBytes, keeping Keep older generations as .1, .2, ... It is safe for
// concurrent use.
type RotatingFile struct {
	// ================================================
	// the configured half: settled once at construction and only read after
	Path     string
	MaxBytes int64
	Keep     int

	// ================================================
	// the live half, guarded by mu because request handlers on different
	// goroutines all log through the same file
	mu   sync.Mutex
	f    *os.File
	size int64
}

// =============================================================================
//  OpenRotating - opens or creates the log file, ready to be written to
// =============================================================================

// OpenRotating opens (or creates) the log file, creating its directory.
func OpenRotating(path string, maxBytes int64, keep int) (*RotatingFile, error) {
	// ===============================
	// a cap of zero or less would rotate on every record, so read it as
	// "not configured" and use the default instead
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}

	// ===============================
	// only a negative count is meaningless; zero is a deliberate choice
	// meaning no history is to be kept at all
	if keep < 0 {
		keep = DefaultKeep
	}

	// ===============================
	// opening now rather than on the first record means an unusable path is
	// reported at start-up, while someone is still watching
	r := &RotatingFile{Path: path, MaxBytes: maxBytes, Keep: keep}
	if err := r.open(); err != nil {
		return nil, err
	}
	return r, nil
}

// =============================================================================
//  Write - appends one record, rolling the file first if it would overflow
// =============================================================================

func (r *RotatingFile) Write(p []byte) (int, error) {
	// ===============================
	// the handle and the size counter are shared, so the whole write is
	// serialised rather than just the file operation
	r.mu.Lock()
	defer r.mu.Unlock()

	// ===============================
	// writing after Close would resurrect a file nobody is watching any more
	if r.f == nil {
		return 0, os.ErrClosed
	}

	// ===============================
	// Rotate before writing, so a single record is never split across files.
	// The size check also stops an oversized first record from rotating a
	// file that is still empty.
	if r.size+int64(len(p)) > r.MaxBytes && r.size > 0 {
		if err := r.rotate(); err != nil {
			// Losing rotation is not worth losing the log line; keep writing.
			fmt.Fprintf(os.Stderr, "log rotation failed: %v\n", err)
		}
	}

	// ===============================
	// the counter follows the bytes actually accepted, so a short write does
	// not drift the point at which the next rotation happens
	n, err := r.f.Write(p)
	r.size += int64(n)
	return n, err
}

// =============================================================================
//  Close - releases the file and makes any later write fail loudly
// =============================================================================

func (r *RotatingFile) Close() error {
	// ===============================
	// Close races with in-flight writes, so it takes the same lock they do
	r.mu.Lock()
	defer r.mu.Unlock()

	// ===============================
	// closing twice is not an error; the second call has nothing left to do
	if r.f == nil {
		return nil
	}

	// ===============================
	// dropping the handle is what makes a later Write report os.ErrClosed
	// instead of writing into a closed descriptor
	err := r.f.Close()
	r.f = nil
	return err
}

// =============================================================================
//  open - attaches to the log file, creating its directory if need be
// =============================================================================

func (r *RotatingFile) open() error {
	// ===============================
	// the configured path may name a directory that does not exist yet, and
	// having no logs because of that is not an acceptable outcome
	if dir := filepath.Dir(r.Path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("creating log directory %s: %w", dir, err)
		}
	}

	// ===============================
	// append rather than truncate, so a restart does not erase the evidence
	// of why the previous run stopped
	f, err := os.OpenFile(r.Path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("opening log file %s: %w", r.Path, err)
	}

	// ===============================
	// a file that cannot be measured cannot be rotated on size, so the
	// handle is given back rather than kept in an unusable state
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}

	// ===============================
	// rotation counts from the file's real length, so an existing log is
	// measured rather than assumed to be empty
	r.f, r.size = f, info.Size()
	return nil
}

// =============================================================================
//  rotate - shifts the generations along and starts a fresh current file
// =============================================================================

// rotate closes the current file, shifts the generations along, and reopens.
func (r *RotatingFile) rotate() error {
	// ===============================
	// the renames below only mean anything once the handle is released
	if err := r.f.Close(); err != nil {
		return err
	}

	// ================================================
	// Drop the oldest, then shift each remaining one down a slot.
	if r.Keep > 0 {
		// ===============================
		// the oldest generation is past the retention the caller asked for,
		// so it goes before anything is moved into its slot
		_ = os.Remove(fmt.Sprintf("%s.%d", r.Path, r.Keep))

		// ===============================
		// walking downwards means each target slot is already free by the
		// time something is renamed into it
		for i := r.Keep - 1; i >= 1; i-- {
			_ = os.Rename(fmt.Sprintf("%s.%d", r.Path, i), fmt.Sprintf("%s.%d", r.Path, i+1))
		}

		// ===============================
		// a missing current file is not a failure — nothing has been logged
		// yet — but any other rename problem is worth reporting
		if err := os.Rename(r.Path, r.Path+".1"); err != nil && !os.IsNotExist(err) {
			// Reopen anyway so logging continues.
			_ = r.open()
			return err
		}
	} else {
		// ===============================
		// Keep of zero means no history is wanted, so the current file is
		// simply discarded rather than renamed
		_ = os.Remove(r.Path)
	}

	// ===============================
	// the replacement file starts empty, so the counter has to start there
	r.size = 0
	return r.open()
}
