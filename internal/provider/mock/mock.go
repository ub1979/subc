// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/mock/mock.go
// Purpose       : A provider that answers with no network and no credential
// =============================================================================

// Package mock provides a provider that answers without any network or
// credential, so the routing and the three API surfaces can be exercised end
// to end in tests and during setup.
package mock

import (
	// ===============================
	// standard library
	"context"
	"strings"
	"time"

	// ===============================
	// own packages
	"github.com/idrak/subc/internal/core"
)

// =============================================================================
//  Provider - the stand-in upstream, backed by nothing but this process
// =============================================================================

type Provider struct {
	// ================================================
	// without a pause the whole reply lands in one frame, which hides exactly
	// the streaming behaviour this provider exists to exercise

	// Delay between tokens, to make streaming visible.
	Delay time.Duration
}

// =============================================================================
//  New - a mock provider paced slowly enough for streaming to be visible
// =============================================================================

// The default delay reads as live typing without making a test that waits for
// a whole reply noticeably slow.
func New() *Provider { return &Provider{Delay: 15 * time.Millisecond} }

// =============================================================================
//  Name - the routing prefix callers put in front of a mock model
// =============================================================================

func (p *Provider) Name() string { return "mock" }

// =============================================================================
//  Health - always ready, since there is no credential that could be missing
// =============================================================================

func (p *Provider) Health(context.Context) error { return nil }

// =============================================================================
//  Models - the single echo model this provider advertises
// =============================================================================

func (p *Provider) Models(context.Context) ([]core.Model, error) {
	// ===============================
	// the catalogue is fixed, and it claims tool support because exercising
	// the tool plumbing is half of what this provider is for
	return []core.Model{{
		ID:           "echo",
		Provider:     "mock",
		UpstreamID:   "echo",
		Family:       "mock",
		ContextLen:   8192,
		MaxOutput:    4096,
		Capabilities: []string{"tools"},
	}}, nil
}

// =============================================================================
//  Chat - echoes the caller back, or fakes a tool call when asked to
// =============================================================================

// Chat echoes the last user message back one word at a time. If the request
// offers tools and the prompt contains "call the tool", it emits a tool call
// instead, so that tool plumbing can be tested without a real provider.
func (p *Provider) Chat(ctx context.Context, req *core.Request) (core.Stream, error) {
	// ================================================
	// working out what to echo, and which of the two behaviours to run

	// ===============================
	// the newest user turn is what a caller expects to hear back, so the
	// history is walked from the end
	var last string
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == core.RoleUser {
			last = req.Messages[i].Text()
			break
		}
	}

	// ===============================
	// the phrase is the test's way of asking for a tool call, and it only
	// means anything when the request actually offered a tool to call
	wantTool := len(req.Tools) > 0 && strings.Contains(strings.ToLower(last), "call the tool")

	// ================================================
	// handing the caller a stream, then producing it in the background

	// ===============================
	// the stream owns its own cancellation so that a client hanging up stops
	// the goroutine below rather than leaving it emitting into nothing
	streamCtx, cancel := context.WithCancel(ctx)
	stream, emit, finish := core.NewStream(streamCtx, cancel, nil)

	go func() {
		// ===============================
		// the stream must be closed on every path out of this goroutine, or a
		// client waits for an end that never comes
		defer finish()

		// ===============================
		// a false emit means the consumer has gone away, and every one of
		// them below returns for that reason
		if !emit(core.Event{Kind: core.EventStart, Model: req.Model}) {
			return
		}

		// ================================================
		// the tool-call rehearsal: a start, arguments split across several
		// deltas, and an end

		if wantTool {
			// ===============================
			// the first offered tool is called, since the point is the shape
			// of the exchange rather than any choice between tools
			name := req.Tools[0].Name
			if !emit(core.Event{Kind: core.EventToolCallStart, Index: 0, ToolCallID: "call_mock_1", ToolName: name}) {
				return
			}

			// ===============================
			// the JSON arguments are deliberately cut mid-token, because a
			// client that only parses whole chunks has to fail here
			for _, chunk := range []string{`{"que`, `ry":"`, last, `"}`} {
				if !emit(core.Event{Kind: core.EventToolCallDelta, Index: 0, ArgsDelta: chunk}) {
					return
				}
			}
			if !emit(core.Event{Kind: core.EventToolCallEnd, Index: 0, ToolCallID: "call_mock_1", ToolName: name}) {
				return
			}

			// ===============================
			// stopping for a tool use is what tells the client the turn is
			// waiting on it, not finished; the counts are plausible fiction
			emit(core.Event{Kind: core.EventDone, StopReason: core.StopToolUse,
				Usage: core.Usage{InputTokens: len(last) / 4, OutputTokens: 8}})
			return
		}

		// ================================================
		// the ordinary reply: the caller's own words, paced word by word

		reply := "You said: " + last
		for i, word := range strings.Fields(reply) {
			// ===============================
			// the separating space rides on the front of the next word, so
			// the concatenated deltas rebuild the sentence exactly
			text := word
			if i > 0 {
				text = " " + word
			}
			if !emit(core.Event{Kind: core.EventTextDelta, Text: text}) {
				return
			}

			// ===============================
			// a cancelled stream must not keep sleeping through the rest of
			// the reply, so the wait races against the context
			select {
			case <-time.After(p.Delay):
			case <-streamCtx.Done():
				return
			}
		}

		// ===============================
		// usage is invented from the character counts, purely so clients that
		// read it have something of the right shape to read
		usage := core.Usage{InputTokens: len(last) / 4, OutputTokens: len(reply) / 4}
		emit(core.Event{Kind: core.EventUsage, Usage: usage})
		emit(core.Event{Kind: core.EventDone, StopReason: core.StopEnd, Usage: usage})
	}()

	// ===============================
	// the stream is handed back before any of it exists, which is the
	// contract every provider owes the server
	return stream, nil
}
