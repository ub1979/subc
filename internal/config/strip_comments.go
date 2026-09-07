// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/config/strip_comments.go
// Purpose       : Removing the comments an annotated config carries
// =============================================================================

package config

// =============================================================================
//  stripComments - makes an annotated config file acceptable to encoding/json
// =============================================================================

// stripComments removes // and /* */ comments that appear outside string
// literals, so a config file can be annotated.
func stripComments(b []byte) []byte {
	// ===============================
	// the result is never longer than the input, so one allocation is enough
	out := make([]byte, 0, len(b))
	// ===============================
	// a comment marker inside a string literal is data, not a comment, so the
	// scanner has to know which of those states it is in
	inString, inLine, inBlock, escaped := false, false, false, false

	// ================================================
	// one pass over the bytes, copying through everything the current state
	// says is real content
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		// ===============================
		// a line comment runs to the newline, and the newline itself is kept
		// so reported line numbers still match the file the user edited
		case inLine:
			if c == '\n' {
				inLine = false
				out = append(out, c)
			}
		// ===============================
		// a block comment swallows everything up to the closing marker
		case inBlock:
			if c == '*' && i+1 < len(b) && b[i+1] == '/' {
				inBlock = false
				i++
			}
		// ===============================
		// inside a string every byte is content; the escape flag stops a
		// backslash-quoted quote from ending the literal early
		case inString:
			out = append(out, c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
		// ===============================
		// a quote outside a string opens one
		case c == '"':
			inString = true
			out = append(out, c)
		// ===============================
		// the two comment openers, whose second byte is stepped over so it
		// cannot be read as an opener of its own
		case c == '/' && i+1 < len(b) && b[i+1] == '/':
			inLine = true
			i++
		case c == '/' && i+1 < len(b) && b[i+1] == '*':
			inBlock = true
			i++
		// ===============================
		// ordinary JSON, copied through untouched
		default:
			out = append(out, c)
		}
	}
	return out
}
