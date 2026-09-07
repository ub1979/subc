// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/idgen/idgen.go
// Purpose       : generation of the opaque ids the wire formats require
// =============================================================================

// Package idgen produces the opaque identifiers the wire formats require.
package idgen

// ===============================
// standard library
import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"
)

// =============================================================================
//  New - a short prefixed identifier for one response
// =============================================================================

// New returns a short random identifier with the given prefix, e.g.
// "chatcmpl-9f2c1a...". Falls back to a timestamp if the system entropy pool
// is unavailable, which is vanishingly unlikely but must not panic a request.
func New(prefix string) string {
	// ===============================
	// 12 bytes is far more entropy than ids that only have to be unique
	// across one server's lifetime actually need
	var b [12]byte

	// ===============================
	// an empty entropy pool must not take a request down with it, so a
	// timestamp stands in: unique enough in practice, never fatal
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
	}

	// ===============================
	// the prefix is the part clients key on, such as "chatcmpl"
	return prefix + "-" + hex.EncodeToString(b[:])
}

// =============================================================================
//  UUID - a random RFC 4122 version 4 identifier
// =============================================================================

// UUID returns a random RFC 4122 version 4 identifier.
func UUID() string {
	// ===============================
	// a UUID is exactly 16 bytes before the version and variant bits are
	// stamped over the random ones
	var b [16]byte

	// ===============================
	// same reasoning as New: a caller waiting on an id gets a shaped value
	// rather than a failed request when entropy is unavailable
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%016x-0000-4000-8000-%012x", time.Now().UnixNano(), time.Now().UnixNano())
	}

	// ===============================
	// RFC 4122 pins the version nibble to 4 and the variant bits to 10, and
	// it is those two bytes that make this parse as a v4 UUID rather than as
	// arbitrary hex
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80

	// ===============================
	// the 8-4-4-4-12 grouping is the only spelling clients recognise
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}
