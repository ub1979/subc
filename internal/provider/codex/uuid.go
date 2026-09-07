// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/codex/uuid.go
// Purpose       : Mints the random session identifier the backend expects
// =============================================================================

package codex

import (
	// ===============================
	// standard library
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"
)

// =============================================================================
//  newUUID - a version 4 UUID, minted without pulling in a dependency
// =============================================================================

// The backend rejects a session_id that is not UUID-shaped, so the format
// matters even though nothing here ever reads the value back.
func newUUID() string {
	// ===============================
	// 16 random bytes is the whole of a v4 UUID; the version and variant bits
	// are overwritten below
	var b [16]byte

	// ===============================
	// a session id only has to be unique, not unguessable, so an entropy
	// failure falls back to the clock rather than failing the turn
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}

	// ===============================
	// version 4 in the high nibble of byte 6, RFC 4122 variant in the top bits
	// of byte 8; without these the string is random but not a valid UUID
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80

	// ===============================
	// hyphenating into 8-4-4-4-12 is what makes the backend accept it
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}
