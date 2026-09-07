// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/core/message.go
// Purpose       : Represents a single authored turn of the conversation
// =============================================================================

package core

// =============================================================================
//  Message - one turn of the conversation
// =============================================================================

// Message is one turn of the conversation.
type Message struct {
	// ================================================
	// the author decides how a provider frames the turn, and the content is a
	// list rather than a string because one turn may mix text, images, tool
	// calls and tool results in a meaningful order
	Role    Role   `json:"role"`
	Content []Part `json:"content"`
}

// =============================================================================
//  Message.Text - the turn reduced to the words a text-only surface can show
// =============================================================================

// Text flattens all text parts of a message, ignoring everything else.
func (m Message) Text() string {
	// ===============================
	// building on a byte slice avoids allocating an intermediate string per
	// part for what is usually a one-part message
	var b []byte

	// ================================================
	// walk the parts in order, keeping only what a plain-text reader can use
	for _, p := range m.Content {
		// ===============================
		// images, tool calls and reasoning have no plain-text rendering here,
		// so they are dropped rather than guessed at
		if p.Kind == PartText {
			// ===============================
			// separate parts were distinct blocks upstream, so they must not
			// be run together into one paragraph
			if len(b) > 0 {
				b = append(b, '\n')
			}

			// ===============================
			// append the block itself
			b = append(b, p.Text...)
		}
	}

	// ===============================
	// return the flattened turn
	return string(b)
}
