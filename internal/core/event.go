// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/core/event.go
// Purpose       : The vocabulary of items that travel along a provider stream
// =============================================================================

package core

// =============================================================================
//  EventKind - the tag that says which fields of an Event are meaningful
// =============================================================================

// EventKind discriminates a stream event.
type EventKind string

// =============================================================================
//  EventKind values - the full life cycle of a streamed turn
// =============================================================================

// ===============================
// every adapter must map its upstream protocol onto exactly these, so a
// surface never has to know which provider produced the stream
const (
	// EventStart is emitted once, before any content, as soon as the upstream
	// has accepted the request. It carries the resolved model id.
	EventStart EventKind = "start"
	// EventTextDelta carries a chunk of assistant text.
	EventTextDelta EventKind = "text_delta"
	// EventThinkingDelta carries a chunk of reasoning text, when the provider
	// exposes it and the config allows forwarding it.
	EventThinkingDelta EventKind = "thinking_delta"
	// EventToolCallStart announces a tool call; Args is usually empty here.
	EventToolCallStart EventKind = "tool_call_start"
	// EventToolCallDelta carries a chunk of the tool call's JSON arguments.
	EventToolCallDelta EventKind = "tool_call_delta"
	// EventToolCallEnd closes a tool call.
	EventToolCallEnd EventKind = "tool_call_end"
	// EventUsage reports token accounting; may arrive at any point.
	EventUsage EventKind = "usage"
	// EventDone is the final event of a successful turn.
	EventDone EventKind = "done"
	// EventError terminates the stream. No further events follow.
	EventError EventKind = "error"
)

// =============================================================================
//  Event - one item on a provider stream
// =============================================================================

// Event is one item on a provider stream.
type Event struct {
	// ================================================
	// one flat struct rather than nine types, because events are pushed
	// through a single channel and a type switch per item would cost more
	// than the unused fields do
	Kind EventKind

	// ================================================
	// Model reports what the upstream actually resolved to, which can differ
	// from what the caller asked for once routing has had its say
	Model string // EventStart

	// ================================================
	// Text is the payload of both content channels; Kind says which one
	Text string // EventTextDelta, EventThinkingDelta

	// ================================================
	// Tool call events. Index is stable per call within a turn.
	Index      int
	ToolCallID string
	ToolName   string
	ArgsDelta  string

	// ================================================
	// accounting and the terminal verdict, both only trustworthy on the
	// events named beside them
	Usage      Usage      // EventUsage, EventDone
	StopReason StopReason // EventDone

	// ================================================
	// Err is the whole content of a failed turn; nothing follows it
	Err error // EventError
}
