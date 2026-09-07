// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/core/collect.go
// Purpose       : Drains a provider stream into one assembled Response
// =============================================================================

package core

// ===============================
// standard library
import "strings"

// =============================================================================
//  Collect - turns a stream of deltas into the single turn a caller asked for
// =============================================================================

// Collect drains a stream into a Response. It always closes the stream.
// A mid-stream error is returned as-is; partial output is discarded, because
// no API surface can honestly present a truncated turn as a complete one.
func Collect(s Stream) (*Response, error) {
	// ===============================
	// the stream owns upstream resources, so it is released on every exit
	// path including the mid-stream error return below
	defer s.Close()

	// ================================================
	// set up the accumulators the event loop fills
	// ===============================
	// StopEnd is the working assumption, so a stream that simply ends still
	// reports a reason a surface can render
	resp := &Response{StopReason: StopEnd}

	// ===============================
	// answer and reasoning are separate channels upstream and must not be
	// interleaved in the assembled turn
	var text, thinking strings.Builder

	// ===============================
	// Preserve call order while accumulating argument deltas by index.
	order := []int{}
	byIndex := map[int]*ToolCall{}

	// ===============================
	// a call may be announced, filled and closed in any interleaving, so the
	// first mention of an index is what creates it and fixes its position
	get := func(i int) *ToolCall {
		tc, ok := byIndex[i]
		if !ok {
			tc = &ToolCall{}
			byIndex[i] = tc
			order = append(order, i)
		}
		return tc
	}

	// ================================================
	// consume the stream to exhaustion, folding each event into the response
	for ev := range s.Events() {
		switch ev.Kind {
		// ===============================
		// the resolved model is only known once the upstream has accepted us
		case EventStart:
			resp.Model = ev.Model

		// ===============================
		// the visible answer
		case EventTextDelta:
			text.WriteString(ev.Text)

		// ===============================
		// reasoning, kept apart so the caller can decide whether to show it
		case EventThinkingDelta:
			thinking.WriteString(ev.Text)

		// ===============================
		// start and end both carry identity as well as arguments, and either
		// may be the only place a provider states the id or the name, so
		// non-empty values overwrite and argument fragments always append
		case EventToolCallStart:
			tc := get(ev.Index)
			if ev.ToolCallID != "" {
				tc.ID = ev.ToolCallID
			}
			if ev.ToolName != "" {
				tc.Name = ev.ToolName
			}
			tc.Args += ev.ArgsDelta

		// ===============================
		// the middle of a call carries arguments only
		case EventToolCallDelta:
			get(ev.Index).Args += ev.ArgsDelta

		// ===============================
		// the closing event, treated exactly like the opening one
		case EventToolCallEnd:
			tc := get(ev.Index)
			if ev.ToolCallID != "" {
				tc.ID = ev.ToolCallID
			}
			if ev.ToolName != "" {
				tc.Name = ev.ToolName
			}
			tc.Args += ev.ArgsDelta

		// ===============================
		// accounting may arrive at any point, and the last word wins
		case EventUsage:
			resp.Usage = ev.Usage

		// ===============================
		// the terminal event, which may restate both the verdict and the
		// accounting; empty values are ignored so it cannot erase what an
		// earlier event already told us
		case EventDone:
			if ev.StopReason != "" {
				resp.StopReason = ev.StopReason
			}
			if ev.Usage != (Usage{}) {
				resp.Usage = ev.Usage
			}

		// ===============================
		// a failed turn is reported whole: everything collected so far is
		// dropped rather than passed off as a complete answer
		case EventError:
			return nil, ev.Err
		}
	}

	// ================================================
	// the stream is exhausted, so freeze the accumulators into the response
	// ===============================
	// the builders are only read once, at the end, to avoid copying the whole
	// answer on every delta
	resp.Text = text.String()
	resp.Thinking = thinking.String()

	// ===============================
	// emit the calls in the order they were announced, which is the order the
	// caller is expected to execute them in
	for _, i := range order {
		tc := byIndex[i]

		// ===============================
		// a call with no arguments must still be valid JSON, or the caller's
		// json.Unmarshal fails on an empty string
		if tc.Args == "" {
			tc.Args = "{}"
		}
		resp.ToolCalls = append(resp.ToolCalls, *tc)
	}

	// ===============================
	// a turn that ends in tool calls is a tool_use turn whatever the provider
	// called it, because the caller must act before the turn can continue
	if len(resp.ToolCalls) > 0 && resp.StopReason == StopEnd {
		resp.StopReason = StopToolUse
	}

	// ===============================
	// the assembled turn
	return resp, nil
}
