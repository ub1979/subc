// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/codex/pump.go
// Purpose       : Translates the upstream Responses SSE stream to core events
// =============================================================================

package codex

import (
	// ===============================
	// standard library
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/core"
	"github.com/idrak/subc/internal/sse"
)

// =============================================================================
//  pump - reads the upstream stream to its end and emits canonical events
// =============================================================================

// pump reads the upstream SSE stream and emits canonical events. It owns the
// response body and closes the event channel exactly once, on every path.
func (p *Provider) pump(ctx context.Context, resp *http.Response, model string, emit func(core.Event) bool, finish func()) {
	// ================================================
	// ownership
	// ================================================

	// ===============================
	// both deferred on entry so every return below — including a panic —
	// releases the connection and closes the channel exactly once
	defer finish()
	defer resp.Body.Close()

	// ===============================
	// the consumer may already be gone by the time the headers land, and emit
	// reporting false is the only signal that it is
	if !emit(core.Event{Kind: core.EventStart, Model: model}) {
		return
	}

	// ================================================
	// stream state
	// ================================================

	// ===============================
	// a 4 MiB line budget: a single tool-call argument blob can be very large,
	// but an unbounded reader would let a broken upstream exhaust memory
	r := sse.NewReader(resp.Body, 4<<20)

	// ===============================
	// Map an upstream output_index to a dense tool-call index, so that a turn
	// mixing text and tool calls still numbers its calls 0,1,2 as the OpenAI
	// wire format expects.
	toolIndex := map[int]int{}
	nextTool := 0

	// ===============================
	// the call id arrives with the item announcement but is sometimes missing
	// from the matching done event, so it is remembered here
	callIDs := map[int]string{}

	// ===============================
	// usage arrives once, at the end; sawUsage distinguishes "nothing reported"
	// from a genuine zero count
	var usage core.Usage
	var sawUsage bool

	// ===============================
	// the default outcome is a clean finish, overwritten only by a tool call or
	// a truncation the backend tells us about
	stop := core.StopEnd

	// ===============================
	// tracks whether a terminal event was seen at all, which is what separates
	// a finished turn from a dropped connection
	completed := false

	// ===============================
	// a helper so every failure path reports the same way; the return value is
	// ignored because we are about to stop reading regardless
	fail := func(err error) {
		emit(core.Event{Kind: core.EventError, Err: err})
	}

	// ================================================
	// the read loop
	// ================================================

	for {
		// ===============================
		// EOF is the normal end of a stream; anything else is either the
		// consumer walking away or a genuine transport failure
		ev, err := r.Next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			if ctx.Err() != nil {
				return // consumer went away; not an error worth reporting
			}
			fail(core.Wrap(err, 502, "stream_read_error", "upstream stream ended unexpectedly"))
			return
		}

		// ===============================
		// keep-alive comments and the OpenAI end sentinel carry no payload, and
		// decoding them would only produce a spurious parse error
		if ev.Data == "" || ev.Data == "[DONE]" {
			continue
		}

		// ===============================
		// an event we cannot decode is skipped rather than fatal: this is an
		// undocumented stream, and one unknown shape must not kill a live turn
		var re responseEvent
		if err := json.Unmarshal([]byte(ev.Data), &re); err != nil {
			if p.opts.Debug {
				log.Printf("codex: unparsable event %q: %v", ev.Data, err)
			}
			continue
		}

		// ===============================
		// the payload's own type wins; the SSE event: name is the fallback, so
		// the backend dropping either one alone still leaves us a name
		kind := re.Type
		if kind == "" {
			kind = ev.Type
		}

		// ===============================
		// the event names are the fastest way to see the backend has changed
		// shape, which is why debug logs them and nothing else
		if p.opts.Debug {
			log.Printf("codex <- %s", kind)
		}

		switch kind {

		// ================================================
		// visible answer text
		// ================================================

		// ===============================
		// empty deltas do occur and would show up downstream as pointless
		// zero-length chunks
		case "response.output_text.delta":
			if re.Delta != "" && !emit(core.Event{Kind: core.EventTextDelta, Text: re.Delta}) {
				return
			}

		// ================================================
		// reasoning
		// ================================================

		// ===============================
		// both spellings have been seen from this backend, and they mean the
		// same thing to a caller, so both map to a thinking delta
		case "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
			if re.Delta != "" && !emit(core.Event{Kind: core.EventThinkingDelta, Text: re.Delta}) {
				return
			}

		// ================================================
		// tool calls
		// ================================================

		// ===============================
		// only function calls concern us; text and reasoning items are already
		// covered by their own delta events
		case "response.output_item.added":
			if re.Item == nil || re.Item.Type != "function_call" {
				continue
			}

			// ===============================
			// first sight of this output slot claims the next dense index, so
			// the caller sees calls numbered from zero with no gaps
			idx, ok := toolIndex[re.OutputIndex]
			if !ok {
				idx = nextTool
				toolIndex[re.OutputIndex] = idx
				nextTool++
			}

			// ===============================
			// call_id is what the caller has to quote when returning a result;
			// the item id is the only usable substitute when it is missing
			id := re.Item.CallID
			if id == "" {
				id = re.Item.ID
			}
			callIDs[idx] = id

			if !emit(core.Event{
				Kind:       core.EventToolCallStart,
				Index:      idx,
				ToolCallID: id,
				ToolName:   re.Item.Name,
			}) {
				return
			}

		// ===============================
		// Arguments before the item announcement: allocate anyway rather than
		// dropping the call.
		case "response.function_call_arguments.delta":
			idx, ok := toolIndex[re.OutputIndex]
			if !ok {
				idx = nextTool
				toolIndex[re.OutputIndex] = idx
				nextTool++
			}
			if re.Delta != "" && !emit(core.Event{
				Kind:      core.EventToolCallDelta,
				Index:     idx,
				ArgsDelta: re.Delta,
			}) {
				return
			}

		// ===============================
		// the closing half of a call; the same guards apply because a done
		// event can be the first one we see for a slot
		case "response.output_item.done":
			if re.Item == nil || re.Item.Type != "function_call" {
				continue
			}
			idx, ok := toolIndex[re.OutputIndex]
			if !ok {
				idx = nextTool
				toolIndex[re.OutputIndex] = idx
				nextTool++
			}

			// ===============================
			// falling back to the id remembered at the start keeps the pair
			// matched even when the done event omits it
			id := re.Item.CallID
			if id == "" {
				id = callIDs[idx]
			}

			// ===============================
			// Arguments are sent as deltas; only fill them in here if we never
			// saw any, otherwise we would duplicate the JSON.
			if !emit(core.Event{
				Kind:       core.EventToolCallEnd,
				Index:      idx,
				ToolCallID: id,
				ToolName:   re.Item.Name,
			}) {
				return
			}

			// ===============================
			// a turn that ended by calling a tool stops for that reason, and
			// the caller has to run the tool before it can continue
			stop = core.StopToolUse

		// ================================================
		// terminal events
		// ================================================

		// ===============================
		// the only event that makes a turn legitimately finished
		case "response.completed":
			completed = true
			if re.Response != nil {

				// ===============================
				// usage is reported once and in full, so it is assigned rather
				// than accumulated
				if u := re.Response.Usage; u != nil {
					usage = core.Usage{InputTokens: u.InputTokens, OutputTokens: u.OutputTokens}
					if u.InputTokenDetails != nil {
						usage.CachedInputTokens = u.InputTokenDetails.CachedTokens
					}
					if u.OutputTokenDetails != nil {
						usage.ReasoningTokens = u.OutputTokenDetails.ReasoningTokens
					}
					sawUsage = true
				}

				// ===============================
				// a completed response can still have been cut off by the token
				// ceiling, and the caller has to be told so it can continue
				if d := re.Response.IncompleteDetails; d != nil && d.Reason == "max_output_tokens" {
					stop = core.StopLength
				}
			}

		// ===============================
		// three spellings of the same thing; the envelope form is more specific
		// than the top-level one, so it wins where both are present
		case "response.failed", "error", "response.error":
			msg := re.Message
			code := re.Code
			if re.Response != nil && re.Response.Error != nil {
				msg = re.Response.Error.Message
				code = re.Response.Error.Code
			}

			// ===============================
			// a failure with no text at all still has to say something the
			// operator can put in a bug report
			if msg == "" {
				msg = "upstream reported a failure without a message"
			}
			if code == "" {
				code = "upstream_error"
			}

			// ===============================
			// the raw event goes along as Upstream so the undocumented shape is
			// recoverable from a log after the fact
			fail(&core.Error{Status: 502, Code: code, Message: msg, Provider: "codex", Upstream: ev.Data})
			return

		// ===============================
		// a turn the backend deliberately cut short: finished, but truncated,
		// which is a different thing from a dropped connection
		case "response.incomplete":
			completed = true
			stop = core.StopLength
		}
	}

	// ================================================
	// after the stream
	// ================================================

	// ===============================
	// The connection ended without a terminal event. Report it rather than
	// presenting a truncated turn as a finished one.
	if !completed {
		fail(core.Errorf(502, "incomplete_stream", "upstream closed the stream before completing the response"))
		return
	}

	// ===============================
	// only report counters we actually received; emitting zeros would look
	// like a free turn to anything metering this
	if sawUsage {
		emit(core.Event{Kind: core.EventUsage, Usage: usage})
	}

	// ===============================
	// the closing event carries the stop reason the caller branches on, and
	// repeats usage so a consumer that reads only this one still sees it
	emit(core.Event{Kind: core.EventDone, StopReason: stop, Usage: usage})
}
