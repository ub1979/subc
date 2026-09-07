// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/anthropic/stream_types.go
// Purpose       : The wire shape of the Messages API server-sent event stream
// =============================================================================

package anthropic

import (
	// ===============================
	// standard library
	"encoding/json"
)

// =============================================================================
//  streamEvent - every event kind decoded into one struct
// =============================================================================

// ===============================
// the stream mixes several unrelated event shapes on one channel, so each
// group below is populated only for the kinds Type names; the pointers are
// what let the pump tell "absent" from "present but empty"
type streamEvent struct {
	// ================================================
	// names which of the groups below carries this event's payload
	Type string `json:"type"`

	// ================================================
	// the upstream index of a content block, counted across all block types
	Index int `json:"index"`

	// ================================================
	// content_block_start: announces a block before any of its deltas arrive
	ContentBlock *struct {
		Type  string          `json:"type"`
		ID    string          `json:"id"`
		Name  string          `json:"name"`
		Input json.RawMessage `json:"input"`
		Text  string          `json:"text"`
	} `json:"content_block"`

	// ================================================
	// content_block_delta and message_delta: the incremental payload, whose
	// meaningful field depends on the delta's own Type
	Delta *struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		PartialJSON string `json:"partial_json"`
		Thinking    string `json:"thinking"`
		StopReason  string `json:"stop_reason"`
	} `json:"delta"`

	// ================================================
	// message_start: the opening envelope, which is where the input token
	// count arrives
	Message *struct {
		Model string `json:"model"`
		Usage *usage `json:"usage"`
	} `json:"message"`

	// ================================================
	// message_delta: output tokens, revised as the response grows
	Usage *usage `json:"usage"`

	// ================================================
	// an in-band failure, which can arrive after the response has already
	// started and so cannot be reported as an HTTP status
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

// =============================================================================
//  usage - the token counts the stream reports
// =============================================================================

type usage struct {
	// ================================================
	// what the prompt cost, and what the answer cost
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`

	// ================================================
	// cache hits are billed differently from fresh input, so they are counted
	// apart rather than folded into InputTokens
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
}
