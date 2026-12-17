// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/anthropicapi/messages.go
// Purpose       : Renders a core stream back out as an Anthropic message
// =============================================================================

package anthropicapi

import (
	// ===============================
	// standard library
	"encoding/json"
	"net/http"

	// ===============================
	// own packages
	"github.com/idrak/subc/internal/core"
	"github.com/idrak/subc/internal/idgen"
	"github.com/idrak/subc/internal/sse"
)

// =============================================================================
//  Handler.blockingResponse - one whole message in a single JSON body
// =============================================================================

func (h *Handler) blockingResponse(w http.ResponseWriter, stream core.Stream, model string) {
	// ===============================
	// nothing has been written yet, so a failure while draining the stream can
	// still be reported with a real HTTP status
	resp, err := core.Collect(stream)
	if err != nil {
		writeError(w, core.AsError(err))
		return
	}

	// ================================================
	// the content blocks, in the order a client replays them
	// ================================================

	// ===============================
	// the slice is made non-nil so that a turn with nothing in it marshals as
	// [] rather than null, which the SDKs iterate over without checking
	content := []map[string]any{}
	if resp.Text != "" {
		content = append(content, map[string]any{"type": "text", "text": resp.Text})
	}

	// ===============================
	// tool calls follow the text in the same array, because this format has
	// no separate field for them
	for _, tc := range resp.ToolCalls {
		// ===============================
		// not every provider issues call ids, but clients need one to match
		// the result they send back on the next turn
		id := tc.ID
		if id == "" {
			id = idgen.New("toolu")
		}
		// ===============================
		// input is embedded as raw JSON rather than a string, since this
		// format carries the arguments already parsed
		content = append(content, map[string]any{
			"type":  "tool_use",
			"id":    id,
			"name":  tc.Name,
			"input": json.RawMessage(tc.Args),
		})
	}

	// ===============================
	// the model echoed here is the client's spelling, not the upstream one it
	// was resolved to, so the answer matches what was asked for
	writeJSON(w, http.StatusOK, map[string]any{
		"id":            idgen.New("msg"),
		"type":          "message",
		"role":          "assistant",
		"model":         model,
		"content":       content,
		"stop_reason":   stopReason(resp.StopReason),
		"stop_sequence": nil,
		"usage": map[string]any{
			"input_tokens":  resp.Usage.InputTokens,
			"output_tokens": resp.Usage.OutputTokens,
		},
	})
}

// =============================================================================
//  Handler.streamResponse - the same message as a run of SSE events
// =============================================================================

// streamResponse emits the Messages event sequence. The block index is shared
// between text and tool_use blocks, which is why it is tracked separately from
// the canonical tool-call index.
func (h *Handler) streamResponse(w http.ResponseWriter, r *http.Request, stream core.Stream, model string) {
	// ===============================
	// every early return below leaves the upstream stream open otherwise, and
	// an abandoned client is the common case
	defer stream.Close()

	// ===============================
	// this is the last failure that can still set a status code: from here on
	// the response is committed
	sw, err := sse.NewWriter(w)
	if err != nil {
		writeError(w, core.Errorf(500, "api_error", "%v", err))
		return
	}

	// ===============================
	// the id is fixed for the whole run, because the opening event is the only
	// place it appears and clients key the message on it
	msgID := idgen.New("msg")

	// ===============================
	// every event in this format is named as well as bodied, and the name is
	// repeated inside the payload, so both travel together
	send := func(kind string, v any) error {
		payload, _ := json.Marshal(v)
		return sw.Send(kind, payload)
	}

	// ===============================
	// the opening event carries the message shell with empty content; the
	// usage totals in it are placeholders that message_delta later corrects
	if err := send("message_start", map[string]any{
		"type": "message_start",
		"message": map[string]any{
			"id":            msgID,
			"type":          "message",
			"role":          "assistant",
			"model":         model,
			"content":       []any{},
			"stop_reason":   nil,
			"stop_sequence": nil,
			"usage":         map[string]any{"input_tokens": 0, "output_tokens": 0},
		},
	}); err != nil {
		return
	}

	// ================================================
	// the state one run of events has to carry
	// ================================================

	// ===============================
	// the wire index counts every block, text and tool_use alike, and starts
	// below zero because no block has been opened yet
	blockIdx := -1

	// ===============================
	// text arrives in fragments, so an open text block stays open until
	// something else needs the index
	textOpen := false

	// ===============================
	// whether the block at blockIdx still needs its stop event; a tool block
	// is closed by its own end event, and closing it again would send a stop
	// for a block the client has already finished
	blockOpen := false

	toolBlock := map[int]int{} // canonical tool index -> wire block index

	// ===============================
	// usage and stop reason are only known at the end, but a provider may
	// never send them, so both start at a defensible default
	var usage core.Usage
	stop := core.StopEnd

	// ===============================
	// closing is idempotent when nothing is open, which lets every branch call
	// it without first checking what came before
	closeBlock := func() error {
		if blockIdx < 0 || !blockOpen {
			return nil
		}
		err := send("content_block_stop", map[string]any{"type": "content_block_stop", "index": blockIdx})
		textOpen = false
		blockOpen = false
		return err
	}

	// ================================================
	// draining the core stream, one event at a time
	// ================================================

	// ===============================
	// a send error means the client is gone, so every branch abandons the run
	// rather than continuing to generate for nobody
	for ev := range stream.Events() {
		switch ev.Kind {

		// ===============================
		// ordinary generated text, forwarded as it arrives
		case core.EventTextDelta:
			// ===============================
			// text resumed after a tool call needs a fresh block, so whatever
			// was open is closed and a new index is taken
			if !textOpen {
				if err := closeBlock(); err != nil {
					return
				}
				blockIdx++
				textOpen = true
				blockOpen = true
				if err := send("content_block_start", map[string]any{
					"type":          "content_block_start",
					"index":         blockIdx,
					"content_block": map[string]any{"type": "text", "text": ""},
				}); err != nil {
					return
				}
			}
			// ===============================
			// the fragment itself, against the index opened above
			if err := send("content_block_delta", map[string]any{
				"type":  "content_block_delta",
				"index": blockIdx,
				"delta": map[string]any{"type": "text_delta", "text": ev.Text},
			}); err != nil {
				return
			}

		case core.EventThinkingDelta:
			// Not forwarded: a thinking block without its signature is invalid
			// input for the next turn, so emitting one would poison replay.

		// ===============================
		// a tool call always begins its own block, which is where its id and
		// name are announced
		case core.EventToolCallStart:
			if err := closeBlock(); err != nil {
				return
			}
			blockIdx++
			blockOpen = true
			// ===============================
			// the canonical index and the wire index diverge as soon as any
			// text block exists, so the pairing has to be remembered
			toolBlock[ev.Index] = blockIdx
			// ===============================
			// not every provider issues call ids, but clients need one to
			// match the result they send back on the next turn
			id := ev.ToolCallID
			if id == "" {
				id = idgen.New("toolu")
			}
			// ===============================
			// input opens empty and is filled by the deltas that follow
			if err := send("content_block_start", map[string]any{
				"type":  "content_block_start",
				"index": blockIdx,
				"content_block": map[string]any{
					"type":  "tool_use",
					"id":    id,
					"name":  ev.ToolName,
					"input": map[string]any{},
				},
			}); err != nil {
				return
			}

		// ===============================
		// a fragment of the call's arguments; without a start event there is
		// no block to attach it to, and an empty fragment tells the client
		// nothing
		case core.EventToolCallDelta:
			bi, ok := toolBlock[ev.Index]
			if !ok || ev.ArgsDelta == "" {
				continue
			}
			// ===============================
			// the fragment goes to the wire index recorded at start, not to
			// whatever block happens to be current
			if err := send("content_block_delta", map[string]any{
				"type":  "content_block_delta",
				"index": bi,
				"delta": map[string]any{"type": "input_json_delta", "partial_json": ev.ArgsDelta},
			}); err != nil {
				return
			}

		// ===============================
		// only the block still open may be closed here; a call that finished
		// out of order was already closed when the next block opened
		case core.EventToolCallEnd:
			if bi, ok := toolBlock[ev.Index]; ok && bi == blockIdx {
				if err := closeBlock(); err != nil {
					return
				}
				blockIdx = bi // keep numbering monotonic for the next block
			}

		// ===============================
		// held back rather than sent now, since usage belongs on message_delta
		// in this format
		case core.EventUsage:
			usage = ev.Usage

		// ===============================
		// the end of the turn; a provider that reports usage only here would
		// otherwise leave the totals at zero
		case core.EventDone:
			stop = ev.StopReason
			if ev.Usage != (core.Usage{}) {
				usage = ev.Usage
			}

		// ===============================
		// the status line is long gone, so the only honest way to report a
		// mid-stream failure is an error event in the stream itself
		case core.EventError:
			cerr := core.AsError(ev.Err)
			h.logf("stream error: %v", cerr)
			_ = send("error", map[string]any{"type": "error", "error": errorBody(cerr)})
			return
		}

		// ===============================
		// the client may have hung up between events, and generating on for a
		// closed connection wastes upstream quota
		if r.Context().Err() != nil {
			return
		}
	}

	// ================================================
	// closing the run
	// ================================================

	// ===============================
	// the last block is still open when the stream ends normally
	if err := closeBlock(); err != nil {
		return
	}

	// ===============================
	// message_delta is where the stop reason and the final output count are
	// reported, which is why they were held back until now
	if err := send("message_delta", map[string]any{
		"type":  "message_delta",
		"delta": map[string]any{"stop_reason": stopReason(stop), "stop_sequence": nil},
		"usage": map[string]any{"output_tokens": usage.OutputTokens},
	}); err != nil {
		return
	}

	// ===============================
	// the event that ends an Anthropic stream; without it clients wait for the
	// connection to time out
	_ = send("message_stop", map[string]any{"type": "message_stop"})
}
