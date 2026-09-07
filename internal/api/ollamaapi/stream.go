// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/ollamaapi/stream.go
// Purpose       : encodes completion output as the newline-delimited JSON
//                 frames an Ollama client decodes
// =============================================================================

package ollamaapi

import (
	// ===============================
	// standard library
	"encoding/json"
	"net/http"
	"strings"
	"time"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/core"
)

// =============================================================================
//  streamNDJSON - writes the completion as one JSON object per line
// =============================================================================

func (h *Handler) streamNDJSON(w http.ResponseWriter, r *http.Request, stream core.Stream, model string, started time.Time, generate bool) {
	// ===============================
	// the upstream connection is released however this function leaves,
	// including the early returns on a dead client
	defer stream.Close()

	// ================================================
	// without a flusher every frame would sit in a buffer until the response
	// ended, which is the opposite of streaming and would look like a hang
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, core.Errorf(500, "streaming_unsupported", "response writer cannot flush"))
		return
	}

	// ================================================
	// x-ndjson, not text/event-stream: Ollama clients run a JSON decoder over
	// the body in a loop, and SSE framing would fail to parse
	w.Header().Set("Content-Type", "application/x-ndjson")

	// ===============================
	// caches and reverse proxies buffer by default, which would collect the
	// whole stream and deliver it at the end as one lump
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")

	// ===============================
	// the status goes out before the first token so the client can start
	// reading while the model is still working
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	// ================================================
	// one encoder for the whole response: it appends the newline that
	// separates frames, which is the entire framing protocol here
	enc := json.NewEncoder(w)
	emit := func(v any) bool {
		// ===============================
		// a write failure means the client hung up; reporting false lets the
		// caller stop pulling from upstream instead of talking to nobody
		if err := enc.Encode(v); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	// ================================================
	// Ollama has no incremental tool-call representation: calls are delivered
	// whole, in the final frame. Accumulate them here.
	type pending struct {
		name string
		args strings.Builder
	}

	// ===============================
	// the map holds the calls and the slice remembers the order they first
	// appeared in, since a map alone would reorder them on every request
	order := []int{}
	calls := map[int]*pending{}
	get := func(i int) *pending {
		// ===============================
		// providers may open a call with a delta rather than a start event, so
		// the slot is created on first sight of the index either way
		if c, ok := calls[i]; ok {
			return c
		}
		c := &pending{}
		calls[i] = c
		order = append(order, i)
		return c
	}

	// ================================================
	// carried across the loop so the final frame can report them; the stop
	// reason defaults to a normal end, which is what a stream that simply
	// closes means
	var usage core.Usage
	stop := core.StopEnd

	for ev := range stream.Events() {
		switch ev.Kind {

		// ================================================
		// visible prose: the frames the user actually watches appear
		case core.EventTextDelta:
			frame := map[string]any{
				"model":      model,
				"created_at": time.Now().UTC().Format(time.RFC3339Nano),
				"done":       false,
			}
			// ===============================
			// the two endpoints differ only in the key the text arrives under
			if generate {
				frame["response"] = ev.Text
			} else {
				frame["message"] = map[string]any{"role": "assistant", "content": ev.Text}
			}
			// ===============================
			// the client is gone, so there is nothing left to write to
			if !emit(frame) {
				return
			}

		// ================================================
		// reasoning text, kept in its own key so clients that render it can,
		// and clients that do not simply see an empty content string
		case core.EventThinkingDelta:
			frame := map[string]any{
				"model":      model,
				"created_at": time.Now().UTC().Format(time.RFC3339Nano),
				"done":       false,
			}
			// ===============================
			// on /api/chat the thinking rides inside the message object, which
			// is where Ollama clients look for it
			if generate {
				frame["thinking"] = ev.Text
			} else {
				frame["message"] = map[string]any{"role": "assistant", "content": "", "thinking": ev.Text}
			}
			// ===============================
			// the client is gone, so there is nothing left to write to
			if !emit(frame) {
				return
			}

		// ================================================
		// a call opens: nothing is emitted, because Ollama has no frame shape
		// for a half-built call
		case core.EventToolCallStart:
			c := get(ev.Index)
			// ===============================
			// the name may arrive on any of the three events, so it is only
			// overwritten when the provider actually supplies one
			if ev.ToolName != "" {
				c.name = ev.ToolName
			}
			c.args.WriteString(ev.ArgsDelta)

		// ===============================
		// argument JSON arrives in fragments and is only valid once whole
		case core.EventToolCallDelta:
			get(ev.Index).args.WriteString(ev.ArgsDelta)

		// ================================================
		// a call closes; some providers only name the tool at this point, so
		// the last word on the name is taken here
		case core.EventToolCallEnd:
			c := get(ev.Index)
			if ev.ToolName != "" {
				c.name = ev.ToolName
			}

		// ===============================
		// token counts may be revised as the stream runs, so the latest
		// reading wins
		case core.EventUsage:
			usage = ev.Usage

		// ================================================
		// the provider's own terminal event, which carries why it stopped and
		// often a final, authoritative usage reading
		case core.EventDone:
			stop = ev.StopReason
			// ===============================
			// an empty usage on the done event means "no new figures", not
			// "zero tokens", so an earlier reading is kept
			if ev.Usage != (core.Usage{}) {
				usage = ev.Usage
			}

		// ================================================
		// the status line went out long ago, so an HTTP error code is no
		// longer available to report this
		case core.EventError:
			cerr := core.AsError(ev.Err)
			h.logf("stream error: %v", cerr)
			// ===============================
			// Mid-stream, the only channel left is a final frame carrying the
			// error, which Ollama clients surface to the user.
			emit(map[string]any{"model": model, "error": cerr.Message, "done": true})
			return
		}

		// ===============================
		// the client hung up or timed out, and continuing would only spend
		// upstream quota on an answer nobody will read
		if r.Context().Err() != nil {
			return
		}
	}

	// ================================================
	// the stream ended cleanly, so the accumulated calls are assembled into
	// the response the terminal frame describes
	resp := &core.Response{Model: model, StopReason: stop, Usage: usage}
	for _, i := range order {
		c := calls[i]
		// ===============================
		// a call whose arguments never arrived still needs a valid JSON
		// object, or the client's own decoder will fail on it
		args := c.args.String()
		if args == "" {
			args = "{}"
		}
		resp.ToolCalls = append(resp.ToolCalls, core.ToolCall{Name: c.name, Args: args})
	}

	// ================================================
	// the terminal frame: "done" plus the timings, and the tool calls the
	// client has not seen at all until now
	final := h.finalFrame(model, resp, started, generate, false)

	// ===============================
	// the text was already delivered as deltas, so the final frame repeats
	// none of it and carries an empty body under the endpoint's own key
	if generate {
		final["response"] = ""
	} else {
		final["message"] = assistantMessage(resp)
	}
	emit(final)
}

// =============================================================================
//  finalFrame - the terminal object that closes a chat or generate response
// =============================================================================

// finalFrame builds the terminal object. The duration fields are what Ollama
// clients read to display tokens/second; they are reported honestly as
// measured here, with the ones we cannot know left at zero.
func (h *Handler) finalFrame(model string, resp *core.Response, started time.Time, generate, blocking bool) map[string]any {
	// ===============================
	// measured over the whole request, which is the only figure this server
	// can honestly claim to know
	elapsed := time.Since(started).Nanoseconds()

	// ===============================
	// Ollama's vocabulary is "stop" or "length"; anything else in core maps
	// onto a normal stop, since clients act only on the truncation case
	reason := "stop"
	if resp.StopReason == core.StopLength {
		reason = "length"
	}

	// ================================================
	// the zeroed durations are the ones with no local counterpart: nothing is
	// loaded and the prompt is evaluated upstream, out of sight
	return map[string]any{
		"model":                model,
		"created_at":           time.Now().UTC().Format(time.RFC3339Nano),
		"done":                 true,
		"done_reason":          reason,
		"total_duration":       elapsed,
		"load_duration":        0,
		"prompt_eval_count":    resp.Usage.InputTokens,
		"prompt_eval_duration": 0,
		"eval_count":           resp.Usage.OutputTokens,
		"eval_duration":        elapsed,
	}
}

// =============================================================================
//  assistantMessage - the "message" object /api/chat reports its answer in
// =============================================================================

func assistantMessage(resp *core.Response) map[string]any {
	// ===============================
	// content is always present, even when empty, because clients index into
	// it without checking
	msg := map[string]any{"role": "assistant", "content": resp.Text}

	// ================================================
	// tool calls appear whole and only here, which is Ollama's only way of
	// reporting them
	if len(resp.ToolCalls) > 0 {
		tc := make([]map[string]any, 0, len(resp.ToolCalls))
		for _, c := range resp.ToolCalls {
			// ===============================
			// RawMessage, so the arguments are emitted as the JSON object the
			// model produced rather than as a quoted string
			tc = append(tc, map[string]any{
				"function": map[string]any{
					"name":      c.Name,
					"arguments": json.RawMessage(c.Args),
				},
			})
		}
		msg["tool_calls"] = tc
	}
	return msg
}
