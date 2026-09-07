// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/sse/event.go
// Purpose       : the decoded form of one dispatched Server-Sent Events frame
// =============================================================================

// Package sse provides a Server-Sent Events reader and writer shared by the
// provider adapters (which consume upstream SSE) and the API surfaces (which
// produce it).
package sse

// =============================================================================
//  Event - one dispatched frame, reduced to the fields the adapters act on
// =============================================================================

// Event is one dispatched SSE message.
type Event struct {
	// ================================================
	// the Anthropic wire names every frame and its adapter switches on that
	// name, while OpenAI and Ollama leave frames unnamed, so an empty Type
	// is a normal reading rather than a parse failure

	// Type is the "event:" field, empty for unnamed events.
	Type string

	// ================================================
	// the spec lets a single payload span several data: lines, so they are
	// rejoined here before anyone tries to decode the result as one JSON
	// document

	// Data is the concatenation of all "data:" lines, newline-joined.
	Data string

	// ================================================
	// carried because the wire offers it, not because we resume from it —
	// this reader never reconnects mid-turn

	// ID is the "id:" field, if any.
	ID string
}
