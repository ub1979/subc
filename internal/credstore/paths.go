// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/credstore/paths.go
// Purpose       : On-disk helpers shared by the file-backed credential sources
// =============================================================================

package credstore

import (
	// ===============================
	// standard library
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// =============================================================================
//  Home - turns a configured path into one the filesystem understands
// =============================================================================

// Home resolves ~ in a configured path.
func Home(p string) string {
	// ===============================
	// an unset setting stays unset; the caller decides on the default, not us
	if p == "" {
		return ""
	}

	// ================================================
	// only the shell expands ~, and these paths come from config files and
	// environment variables that never went through a shell
	if strings.HasPrefix(p, "~/") {
		// ===============================
		// a machine with no discoverable home is left with the literal path
		// rather than a wrong guess
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, p[2:])
		}
	}

	// ===============================
	// absolute and relative paths are already what they claim to be
	return p
}

// =============================================================================
//  writeJSONAtomic - replaces a credential file without ever half-writing it
// =============================================================================

// writeJSONAtomic replaces a credential file without ever leaving a truncated
// file behind, and with owner-only permissions.
func writeJSONAtomic(path string, v any) error {
	// ===============================
	// indented, because the vendor CLIs and their users read these files by
	// hand when a login goes wrong
	buf, err := json.MarshalIndent(v, "", "  ")

	// ===============================
	// an unencodable value must not reach the point of touching the real file
	if err != nil {
		return err
	}

	// ================================================
	// the temporary file has to share a directory with the target, because a
	// rename is only atomic within one filesystem
	dir := filepath.Dir(path)

	// ===============================
	// 0700 so a first-ever login does not leave the config directory open to
	// other users on a shared machine
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	// ===============================
	// writing beside the target rather than over it
	tmp, err := os.CreateTemp(dir, ".cred-*.tmp")
	if err != nil {
		return err
	}

	// ================================================
	// on every failure below the half-written file must not survive; the
	// rename makes this a no-op on the success path
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	// ===============================
	// CreateTemp opens at 0600 already, but the umask is not ours to trust
	// with a bearer token
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}

	// ===============================
	// the credential goes to the temporary file, so the real one is still
	// intact and readable if this fails
	if _, err := tmp.Write(buf); err != nil {
		tmp.Close()
		return err
	}

	// ===============================
	// closing is where a full disk finally reports itself, so the error
	// matters as much as the write's
	if err := tmp.Close(); err != nil {
		return err
	}

	// ===============================
	// the rename is the commit point: a concurrent reader sees either the old
	// credential or the new one, never a truncated file
	return os.Rename(tmpName, path)
}
