// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/anthropic/pump.go
// Purpose       : Translating the Messages API event stream into core events
// =============================================================================

package anthropic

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
//  pump - reads the upstream stream to its end, emitting canonical events
// =============================================================================

// pump translates Messages API SSE into canonical events.
func (p *Provider) pump(ctx context.Context, resp *http.Response, model string, emit func(core.Event) bool, finish func()) {
	// ===============================
	// this goroutine owns the response body, so closing it and closing the
	// stream are both its responsibility however the loop ends
	defer finish()
	defer resp.Body.Close()

	// ===============================
	// a consumer that has already gone away makes everything below pointless
	if !emit(core.Event{Kind: core.EventStart, Model: model}) {
		return
	}

	// ================================================
	// reader and per-stream state
	// ================================================

	// ===============================
	// the cap bounds a single event, which matters because a tool call's
	// arguments arrive as one growing JSON document
	r := sse.NewReader(resp.Body, 4<<20)

	// Content blocks are indexed across all types; map those indices onto a
	// dense tool-call numbering.
	toolIndex := map[int]int{}
	nextTool := 0

	// ===============================
	// usage arrives in pieces across several events, so it is accumulated and
	// only reported once the response is complete
	var acc core.Usage

	// ===============================
	// a stream that ends without saying why is treated as a failure below, so
	// the reason and the fact one was seen are tracked separately
	stop := core.StopEnd
	sawStop := false

	for {
		// ================================================
		// pull the next event
		// ================================================

		// ===============================
		// EOF is the normal end of a completed response; a cancelled context
		// means the consumer walked away and needs no error told to it; and
		// anything else is a genuine transport failure mid-response
		ev, err := r.Next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			if ctx.Err() != nil {
				return
			}
			emit(core.Event{Kind: core.EventError,
				Err: core.Wrap(err, 502, "stream_read_error", "upstream stream ended unexpectedly")})
			return
		}

		// ===============================
		// keep-alive comments arrive with no data and carry no meaning
		if ev.Data == "" {
			continue
		}

		// ===============================
		// one unreadable event is not worth abandoning a response over, so it
		// is logged when debugging and otherwise skipped
		var se streamEvent
		if err := json.Unmarshal([]byte(ev.Data), &se); err != nil {
			if p.opts.Debug {
				log.Printf("claude: unparsable event %q: %v", ev.Data, err)
			}
			continue
		}

		// ===============================
		// the kind is normally inside the payload, but the SSE event field is
		// an equally valid place for it to be named
		kind := se.Type
		if kind == "" {
			kind = ev.Type
		}

		// ================================================
		// dispatch on the event kind
		// ================================================

		switch kind {

		// ===============================
		// the opening envelope is where the prompt's token cost is stated,
		// before any of the answer has been generated
		case "message_start":
			if se.Message != nil && se.Message.Usage != nil {
				acc.InputTokens = se.Message.Usage.InputTokens
				acc.CachedInputTokens = se.Message.Usage.CacheReadInputTokens
			}

		// ===============================
		// only tool blocks need announcing; text and thinking are recognised
		// from their deltas alone, so their starts carry nothing to forward
		case "content_block_start":
			if se.ContentBlock == nil {
				continue
			}
			if se.ContentBlock.Type != "tool_use" {
				continue
			}

			// ===============================
			// remembering the upstream index against a dense one is what lets
			// the deltas that follow be attributed to the right call
			idx := nextTool
			toolIndex[se.Index] = idx
			nextTool++
			if !emit(core.Event{
				Kind:       core.EventToolCallStart,
				Index:      idx,
				ToolCallID: se.ContentBlock.ID,
				ToolName:   se.ContentBlock.Name,
			}) {
				return
			}

		// ===============================
		// the delta's own type says which stream of the answer it belongs to;
		// an empty fragment is skipped rather than emitted as a no-op event
		case "content_block_delta":
			if se.Delta == nil {
				continue
			}
			switch se.Delta.Type {
			case "text_delta":
				if se.Delta.Text != "" && !emit(core.Event{Kind: core.EventTextDelta, Text: se.Delta.Text}) {
					return
				}
			case "thinking_delta":
				if se.Delta.Thinking != "" && !emit(core.Event{Kind: core.EventThinkingDelta, Text: se.Delta.Thinking}) {
					return
				}
			case "input_json_delta":
				// ===============================
				// a fragment for a block never announced as a tool call has
				// nowhere to go, so it is dropped rather than misattributed
				idx, ok := toolIndex[se.Index]
				if !ok {
					continue
				}
				if se.Delta.PartialJSON != "" && !emit(core.Event{
					Kind:      core.EventToolCallDelta,
					Index:     idx,
					ArgsDelta: se.Delta.PartialJSON,
				}) {
					return
				}
			}

		// ===============================
		// only a tool block's end is worth reporting; the end of text needs no
		// marker because the arguments are what have to be closed off
		case "content_block_stop":
			if idx, ok := toolIndex[se.Index]; ok {
				if !emit(core.Event{Kind: core.EventToolCallEnd, Index: idx}) {
					return
				}
			}

		// ===============================
		// the closing envelope revises the output count and states why the
		// model stopped, which the caller reads to decide whether to continue
		case "message_delta":
			if se.Usage != nil {
				acc.OutputTokens = se.Usage.OutputTokens
			}
			if se.Delta != nil && se.Delta.StopReason != "" {
				sawStop = true
				switch se.Delta.StopReason {
				case "max_tokens":
					stop = core.StopLength
				case "tool_use":
					stop = core.StopToolUse
				case "refusal":
					stop = core.StopFiltered
				default:
					stop = core.StopEnd
				}
			}

		case "message_stop":
			// terminal; loop exits on EOF

		// ===============================
		// a failure raised after the headers were accepted can only be
		// reported in-band, and the raw event is carried along so an operator
		// can see what the API actually said
		case "error":
			msg := "upstream reported a failure"
			code := "upstream_error"
			if se.Error != nil {
				if se.Error.Message != "" {
					msg = se.Error.Message
				}
				if se.Error.Type != "" {
					code = se.Error.Type
				}
			}
			emit(core.Event{Kind: core.EventError,
				Err: &core.Error{Status: 502, Code: code, Message: msg, Provider: "claude", Upstream: ev.Data}})
			return
		}
	}

	// ================================================
	// close the stream out
	// ================================================

	// ===============================
	// a connection dropped mid-answer looks exactly like a clean EOF, so the
	// missing stop reason is the only signal that the response is truncated
	if !sawStop {
		emit(core.Event{Kind: core.EventError,
			Err: core.Errorf(502, "incomplete_stream", "upstream closed the stream before completing the response")})
		return
	}

	// ===============================
	// usage is reported on its own as well as on the terminal event, because
	// consumers that only watch for one of the two still need the numbers
	emit(core.Event{Kind: core.EventUsage, Usage: acc})
	emit(core.Event{Kind: core.EventDone, StopReason: stop, Usage: acc})
}
