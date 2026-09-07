// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/codex/stream_types.go
// Purpose       : The Responses-API SSE event shapes this adapter reads
// =============================================================================

package codex

// =============================================================================
//  responseEvent - one decoded SSE payload from the Responses stream
// =============================================================================

// responseEvent covers the fields we read from the Responses SSE stream.
// The backend names events both in the SSE `event:` field and in a `type`
// field inside the payload; we read the payload first and fall back to the
// SSE name, so a change in either place alone does not break the adapter.
//
// Every field here is a guess at an undocumented protocol. Unknown fields are
// simply ignored by encoding/json, which is what lets the backend add to the
// stream without breaking this adapter.
type responseEvent struct {
	// ================================================
	// the event name as carried inside the payload; the SSE event: line is the
	// fallback when this is absent
	Type string `json:"type"`

	// ================================================
	// which output slot this event belongs to. It is not dense and not a tool
	// index: a turn that mixes text and calls leaves gaps, which is why the
	// pump keeps its own mapping.
	OutputIndex int `json:"output_index"`

	// ================================================
	// the backend's own id for the item, used only when no call_id came with it
	ItemID string `json:"item_id"`

	// ================================================
	// the incremental piece — text, reasoning summary, or tool arguments,
	// depending entirely on the event name
	Delta string `json:"delta"`

	// ================================================
	// the accumulated value on a .done event; unused today because the deltas
	// already reconstruct it, and reading both would duplicate the content
	Text string `json:"text"`

	// ================================================
	// the complete argument JSON on an arguments .done event, kept for the
	// same reason and with the same caveat
	Arguments string `json:"arguments"`

	// ================================================
	// present on output_item.added / .done: the thing being started or finished
	Item *responseItem `json:"item"`

	// ================================================
	// present on the terminal events, carrying the outcome of the whole turn
	Response *struct {
		// ================================================
		// completed / incomplete / failed, as the backend judges it
		Status string `json:"status"`

		// ================================================
		// says why a turn stopped short; max_output_tokens is the one reason
		// the adapter translates into a distinct stop reason
		IncompleteDetails *struct {
			Reason string `json:"reason"`
		} `json:"incomplete_details"`

		// ================================================
		// billing counters, sent once at the end rather than accumulated
		Usage *struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`

			// ================================================
			// the cached portion of the input, which is priced differently and
			// so has to be reported separately
			InputTokenDetails *struct {
				CachedTokens int `json:"cached_tokens"`
			} `json:"input_tokens_details"`

			// ================================================
			// reasoning tokens are billed as output but never appear in the
			// text, so a caller cannot derive this from what it received
			OutputTokenDetails *struct {
				ReasoningTokens int `json:"reasoning_tokens"`
			} `json:"output_tokens_details"`
		} `json:"usage"`

		// ================================================
		// a failure reported inside a response envelope rather than as a
		// top-level error event
		Error *struct {
			Message string `json:"message"`
			Code    string `json:"code"`
			Type    string `json:"type"`
		} `json:"error"`
	} `json:"response"`

	// ================================================
	// Top-level error events.
	//
	// The backend has been seen reporting a failure both ways, so both are
	// read and whichever arrived is used.
	Message string `json:"message"`
	Code    string `json:"code"`
}

// =============================================================================
//  responseItem - one output item announced on the stream
// =============================================================================

type responseItem struct {
	// ================================================
	// only function_call matters to this adapter; message and reasoning items
	// are already covered by their delta events
	Type string `json:"type"`

	// ================================================
	// the backend's item id, used as the call id when no call_id was sent
	ID string `json:"id"`

	// ================================================
	// the function the model wants called
	Name string `json:"name"`

	// ================================================
	// the id the caller must quote when returning the result, which is what
	// pairs a result back to its call
	CallID string `json:"call_id"`

	// ================================================
	// the complete arguments on a done item; ignored because the deltas
	// already carry them and using both would emit the JSON twice
	Arguments string `json:"arguments"`

	// ================================================
	// the item's own completion state, reported but not acted on
	Status string `json:"status"`
}
