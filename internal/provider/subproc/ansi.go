// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/subproc/ansi.go
// Purpose       : Removes terminal escape sequences from a CLI's output
// =============================================================================

package subproc

import (
	// ===============================
	// standard library
	"strings"
)

// =============================================================================
//  stripANSI - the CLI's text with its terminal decoration taken out
// =============================================================================

// stripANSI removes CSI and OSC escape sequences, which CLIs emit even when
// not attached to a terminal.
func stripANSI(s string) string {
	// ===============================
	// the result is never longer than the input, so one allocation is enough
	var b strings.Builder
	b.Grow(len(s))

	// ===============================
	// the string is walked byte by byte rather than by rune, because every
	// byte of an escape sequence is ASCII and the rest is copied through
	for i := 0; i < len(s); {
		// ===============================
		// an ESC as the very last byte is a sequence split across two reads,
		// which is copied out and left for the client to cope with
		if s[i] == 0x1b && i+1 < len(s) {
			switch s[i+1] {
			// ===============================
			// a CSI sequence runs until its final byte, which is the first
			// one in the 0x40-0x7e range
			case '[':
				j := i + 2
				for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
					j++
				}
				i = j + 1
				continue

			// ===============================
			// an OSC sequence carries a string, such as a window title, and
			// runs until the BEL that terminates it
			case ']':
				j := i + 2
				for j < len(s) && s[j] != 0x07 {
					j++
				}
				i = j + 1
				continue
			}
		}

		// ===============================
		// anything that is not the start of a sequence is content
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}
