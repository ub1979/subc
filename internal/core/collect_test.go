// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/core/collect_test.go
// Purpose       : Behaviour tests for draining a stream into an assembled Response
// =============================================================================

package core

// ===============================
// standard library
import (
	"context"
	"errors"
	"testing"
)

// =============================================================================
//  streamOf - a stand-in adapter that replays a fixed list of events
// =============================================================================

// streamOf builds a Stream that emits the given events and then finishes.
func streamOf(events ...Event) Stream {
	// ===============================
	// a real adapter always has a cancellable context behind it, so the tests
	// exercise the same teardown path production does
	ctx, cancel := context.WithCancel(context.Background())
	s, emit, finish := NewStream(ctx, cancel, nil)

	// ================================================
	// produce from a goroutine, because emit blocks once the buffer fills and
	// Collect is the only thing draining it
	go func() {
		// ===============================
		// closing the channel is what ends Collect's range loop, so it must
		// happen however the producer leaves
		defer finish()

		for _, ev := range events {
			// ===============================
			// a false return means the consumer is gone, which in production
			// is the signal to stop reading upstream
			if !emit(ev) {
				return
			}
		}
	}()

	return s
}

// =============================================================================
//  TestCollectAssemblesTextAndUsage - text deltas join up, metadata survives
// =============================================================================

// TestCollectAssemblesTextAndUsage checks the ordinary text-only turn.
func TestCollectAssemblesTextAndUsage(t *testing.T) {
	// ===============================
	// the plain case: a start, two text fragments and a clean finish
	resp, err := Collect(streamOf(
		Event{Kind: EventStart, Model: "m"},
		Event{Kind: EventTextDelta, Text: "Hello"},
		Event{Kind: EventTextDelta, Text: ", world"},
		Event{Kind: EventDone, StopReason: StopEnd, Usage: Usage{InputTokens: 3, OutputTokens: 4}},
	))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// ===============================
	// fragments must join with no separator: they are one sentence split by
	// the transport, not two blocks
	if resp.Text != "Hello, world" {
		t.Fatalf("text = %q", resp.Text)
	}

	// ===============================
	// the resolved model and the accounting both have to survive the fold
	if resp.Model != "m" || resp.Usage.OutputTokens != 4 {
		t.Fatalf("resp = %+v", resp)
	}
}

// =============================================================================
//  TestCollectAssemblesToolCalls - interleaved argument fragments reassemble
// =============================================================================

// Tool-call arguments arrive as fragments across several events and must be
// concatenated in order, with the call order preserved.
func TestCollectAssemblesToolCalls(t *testing.T) {
	// ===============================
	// the deltas are deliberately interleaved between the two calls, which is
	// what a real provider does when it streams calls in parallel
	resp, err := Collect(streamOf(
		Event{Kind: EventToolCallStart, Index: 0, ToolCallID: "c0", ToolName: "search"},
		Event{Kind: EventToolCallStart, Index: 1, ToolCallID: "c1", ToolName: "fetch"},
		Event{Kind: EventToolCallDelta, Index: 1, ArgsDelta: `{"url"`},
		Event{Kind: EventToolCallDelta, Index: 0, ArgsDelta: `{"q":`},
		Event{Kind: EventToolCallDelta, Index: 0, ArgsDelta: `"go"}`},
		Event{Kind: EventToolCallDelta, Index: 1, ArgsDelta: `:"x"}`},
		Event{Kind: EventDone},
	))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// ===============================
	// two indices were mentioned, so two calls must come back
	if len(resp.ToolCalls) != 2 {
		t.Fatalf("got %d calls: %+v", len(resp.ToolCalls), resp.ToolCalls)
	}

	// ===============================
	// call 0 was announced first, so it must still be first despite call 1's
	// arguments arriving ahead of it
	if resp.ToolCalls[0].Name != "search" || resp.ToolCalls[0].Args != `{"q":"go"}` {
		t.Fatalf("call 0 = %+v", resp.ToolCalls[0])
	}

	// ===============================
	// call 1's fragments must reassemble into valid JSON in arrival order
	if resp.ToolCalls[1].Args != `{"url":"x"}` {
		t.Fatalf("call 1 = %+v", resp.ToolCalls[1])
	}

	// ===============================
	// A turn that ends in tool calls must report tool_use even when the
	// provider only said "stop".
	if resp.StopReason != StopToolUse {
		t.Fatalf("stop reason = %q", resp.StopReason)
	}
}

// =============================================================================
//  TestCollectDefaultsEmptyToolArgs - an argument-free call still yields JSON
// =============================================================================

// A tool call with no argument deltas must still produce valid JSON, or the
// caller's json.Unmarshal fails on an empty string.
func TestCollectDefaultsEmptyToolArgs(t *testing.T) {
	// ===============================
	// a zero-argument tool is announced and never filled, which is the case
	// that used to hand the caller an empty string
	resp, err := Collect(streamOf(
		Event{Kind: EventToolCallStart, Index: 0, ToolCallID: "c", ToolName: "now"},
		Event{Kind: EventDone},
	))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// ===============================
	// an empty object is the only value the caller can decode
	if resp.ToolCalls[0].Args != "{}" {
		t.Fatalf("args = %q", resp.ToolCalls[0].Args)
	}
}

// =============================================================================
//  TestCollectPropagatesError - a mid-stream failure reaches the caller intact
// =============================================================================

// TestCollectPropagatesError checks that classification survives collection.
func TestCollectPropagatesError(t *testing.T) {
	// ===============================
	// the status is what the surface answers with, so it is what must survive
	want := Errorf(429, "rate_limit_exceeded", "slow down")

	// ===============================
	// text arrives before the failure, and must not be presented as a
	// complete turn once the failure lands
	_, err := Collect(streamOf(
		Event{Kind: EventTextDelta, Text: "partial"},
		Event{Kind: EventError, Err: want},
	))
	if err == nil {
		t.Fatal("expected an error")
	}

	// ===============================
	// errors.As rather than a type assertion, because a surface may have
	// wrapped the error on its way out
	var ce *Error
	if !errors.As(err, &ce) || ce.Status != 429 {
		t.Fatalf("err = %v", err)
	}
}
