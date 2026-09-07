// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/openaiapi/completions.go
// Purpose       : Renders a core stream back out as a chat completion
// =============================================================================

package openaiapi

import (
	// ===============================
	// standard library
	"encoding/json"
	"net/http"
	"time"

	// ===============================
	// own packages
	"github.com/idrak/subc/internal/core"
	"github.com/idrak/subc/internal/idgen"
	"github.com/idrak/subc/internal/sse"
)

// =============================================================================
//  Handler.blockingResponse - one whole completion in a single JSON body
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
	// the assistant message
	// ================================================

	// ===============================
	// the role is fixed for this surface; only the payload varies
	msg := map[string]any{"role": "assistant"}

	// content must be present, and null rather than "" when the turn produced
	// only tool calls — clients branch on exactly that.
	if resp.Text != "" || len(resp.ToolCalls) == 0 {
		msg["content"] = resp.Text
	} else {
		msg["content"] = nil
	}

	// ===============================
	// the key is omitted entirely when the model called nothing, since an
	// empty array reads to some clients as "a tool call is coming"
	if len(resp.ToolCalls) > 0 {
		calls := make([]map[string]any, 0, len(resp.ToolCalls))
		for i, tc := range resp.ToolCalls {
			// ===============================
			// not every provider issues call ids, but clients need one to
			// match the result they send back on the next turn
			id := tc.ID
			if id == "" {
				id = idgen.New("call")
			}
			// ===============================
			// the position is what a client keys on when several calls come
			// back together, and "function" is the only type this surface has
			calls = append(calls, map[string]any{
				"index": i,
				"id":    id,
				"type":  "function",
				"function": map[string]string{
					"name":      tc.Name,
					"arguments": tc.Args,
				},
			})
		}
		msg["tool_calls"] = calls
	}

	// ===============================
	// the model echoed here is the client's spelling, not the upstream one it
	// was resolved to, so the answer matches what was asked for
	writeJSON(w, http.StatusOK, map[string]any{
		"id":      idgen.New("chatcmpl"),
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   model,
		"choices": []map[string]any{{
			"index":         0,
			"message":       msg,
			"finish_reason": finishReason(resp.StopReason),
		}},
		"usage": usageJSON(resp.Usage),
	})
}

// =============================================================================
//  Handler.streamResponse - the same completion as a run of SSE chunks
// =============================================================================

func (h *Handler) streamResponse(w http.ResponseWriter, r *http.Request, stream core.Stream, model string, includeUsage bool) {
	// ===============================
	// every early return below leaves the upstream stream open otherwise, and
	// an abandoned client is the common case
	defer stream.Close()

	// ===============================
	// this is the last failure that can still set a status code: from here on
	// the response is committed
	sw, err := sse.NewWriter(w)
	if err != nil {
		writeError(w, core.Errorf(500, "streaming_unsupported", "%v", err))
		return
	}

	// ===============================
	// id and timestamp are fixed for the whole run, because every chunk has to
	// repeat them identically for a client to stitch the answer together
	id := idgen.New("chatcmpl")
	created := time.Now().Unix()

	// ===============================
	// every chunk shares one envelope and differs only in the delta, so the
	// envelope is written once here
	chunk := func(delta map[string]any, finish any) error {
		choice := map[string]any{"index": 0, "delta": delta, "finish_reason": finish}
		payload, _ := json.Marshal(map[string]any{
			"id":      id,
			"object":  "chat.completion.chunk",
			"created": created,
			"model":   model,
			"choices": []map[string]any{choice},
		})
		return sw.Send("", payload)
	}

	// The first chunk announces the role; many clients rely on it.
	if err := chunk(map[string]any{"role": "assistant", "content": ""}, nil); err != nil {
		return
	}

	// Track which tool-call indices have been announced, since the OpenAI
	// format sends id and name once and arguments as deltas thereafter.
	announced := map[int]bool{}

	// ===============================
	// usage and stop reason are only known at the end, but a provider may
	// never send them, so both start at a defensible default
	var usage core.Usage
	stop := core.StopEnd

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
			if err := chunk(map[string]any{"content": ev.Text}, nil); err != nil {
				return
			}

		case core.EventThinkingDelta:
			// Reasoning is surfaced on a non-standard field so that clients
			// which ignore unknown keys are unaffected.
			if err := chunk(map[string]any{"reasoning_content": ev.Text}, nil); err != nil {
				return
			}

		// ===============================
		// the opening frame of a tool call, which is the only one carrying the
		// id and the name
		case core.EventToolCallStart:
			announced[ev.Index] = true
			id := ev.ToolCallID
			if id == "" {
				id = idgen.New("call")
			}
			if err := chunk(map[string]any{"tool_calls": []map[string]any{{
				"index": ev.Index,
				"id":    id,
				"type":  "function",
				"function": map[string]string{
					"name":      ev.ToolName,
					"arguments": "",
				},
			}}}, nil); err != nil {
				return
			}

		// ===============================
		// a fragment of the call's arguments
		case core.EventToolCallDelta:
			// ===============================
			// some providers never send a start event, and a client that has
			// not seen the id and name cannot use the arguments, so synthesise
			// the opening frame here
			if !announced[ev.Index] {
				announced[ev.Index] = true
				if err := chunk(map[string]any{"tool_calls": []map[string]any{{
					"index":    ev.Index,
					"id":       idgen.New("call"),
					"type":     "function",
					"function": map[string]string{"name": ev.ToolName, "arguments": ""},
				}}}, nil); err != nil {
					return
				}
			}
			// ===============================
			// an empty fragment would cost a frame and tell the client nothing
			if ev.ArgsDelta == "" {
				continue
			}
			// ===============================
			// only the index and the fragment travel now: repeating the name
			// would make some clients concatenate it twice
			if err := chunk(map[string]any{"tool_calls": []map[string]any{{
				"index":    ev.Index,
				"function": map[string]string{"arguments": ev.ArgsDelta},
			}}}, nil); err != nil {
				return
			}

		// ===============================
		// held back rather than sent now, since usage belongs on the final
		// chunk in this format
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

		case core.EventError:
			// The status line is long gone, so the only honest way to report a
			// mid-stream failure is an error frame followed by [DONE].
			cerr := core.AsError(ev.Err)
			h.logf("stream error: %v", cerr)
			payload, _ := json.Marshal(map[string]any{"error": errorBody(cerr)})
			_ = sw.Send("", payload)
			_ = sw.Send("", []byte("[DONE]"))
			return
		}

		// ===============================
		// the client may have hung up between frames, and generating on for a
		// closed connection wastes upstream quota
		if r.Context().Err() != nil {
			return
		}
	}

	// ================================================
	// closing the run
	// ================================================

	// ===============================
	// an empty delta carrying the finish reason is how this format says the
	// message is complete
	if err := chunk(map[string]any{}, finishReason(stop)); err != nil {
		return
	}

	// ===============================
	// the usage chunk has no choices at all, which is what marks it as a
	// totals frame rather than another piece of the message
	if includeUsage {
		payload, _ := json.Marshal(map[string]any{
			"id":      id,
			"object":  "chat.completion.chunk",
			"created": created,
			"model":   model,
			"choices": []map[string]any{},
			"usage":   usageJSON(usage),
		})
		_ = sw.Send("", payload)
	}

	// ===============================
	// the sentinel that ends an OpenAI stream; without it clients wait for the
	// connection to time out
	_ = sw.Send("", []byte("[DONE]"))
}
