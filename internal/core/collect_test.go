package core

import (
	"context"
	"errors"
	"testing"
)

func streamOf(events ...Event) Stream {
	ctx, cancel := context.WithCancel(context.Background())
	s, emit, finish := NewStream(ctx, cancel, nil)
	go func() {
		defer finish()
		for _, ev := range events {
			if !emit(ev) {
				return
			}
		}
	}()
	return s
}

func TestCollectAssemblesTextAndUsage(t *testing.T) {
	resp, err := Collect(streamOf(
		Event{Kind: EventStart, Model: "m"},
		Event{Kind: EventTextDelta, Text: "Hello"},
		Event{Kind: EventTextDelta, Text: ", world"},
		Event{Kind: EventDone, StopReason: StopEnd, Usage: Usage{InputTokens: 3, OutputTokens: 4}},
	))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Text != "Hello, world" {
		t.Fatalf("text = %q", resp.Text)
	}
	if resp.Model != "m" || resp.Usage.OutputTokens != 4 {
		t.Fatalf("resp = %+v", resp)
	}
}

// Tool-call arguments arrive as fragments across several events and must be
// concatenated in order, with the call order preserved.
func TestCollectAssemblesToolCalls(t *testing.T) {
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
	if len(resp.ToolCalls) != 2 {
		t.Fatalf("got %d calls: %+v", len(resp.ToolCalls), resp.ToolCalls)
	}
	if resp.ToolCalls[0].Name != "search" || resp.ToolCalls[0].Args != `{"q":"go"}` {
		t.Fatalf("call 0 = %+v", resp.ToolCalls[0])
	}
	if resp.ToolCalls[1].Args != `{"url":"x"}` {
		t.Fatalf("call 1 = %+v", resp.ToolCalls[1])
	}
	// A turn that ends in tool calls must report tool_use even when the
	// provider only said "stop".
	if resp.StopReason != StopToolUse {
		t.Fatalf("stop reason = %q", resp.StopReason)
	}
}

// A tool call with no argument deltas must still produce valid JSON, or the
// caller's json.Unmarshal fails on an empty string.
func TestCollectDefaultsEmptyToolArgs(t *testing.T) {
	resp, err := Collect(streamOf(
		Event{Kind: EventToolCallStart, Index: 0, ToolCallID: "c", ToolName: "now"},
		Event{Kind: EventDone},
	))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.ToolCalls[0].Args != "{}" {
		t.Fatalf("args = %q", resp.ToolCalls[0].Args)
	}
}

func TestCollectPropagatesError(t *testing.T) {
	want := Errorf(429, "rate_limit_exceeded", "slow down")
	_, err := Collect(streamOf(
		Event{Kind: EventTextDelta, Text: "partial"},
		Event{Kind: EventError, Err: want},
	))
	if err == nil {
		t.Fatal("expected an error")
	}
	var ce *Error
	if !errors.As(err, &ce) || ce.Status != 429 {
		t.Fatalf("err = %v", err)
	}
}
