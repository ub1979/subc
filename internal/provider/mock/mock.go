// Package mock provides a provider that answers without any network or
// credential, so the routing and the three API surfaces can be exercised end
// to end in tests and during setup.
package mock

import (
	"context"
	"strings"
	"time"

	"github.com/idrak/subc/internal/core"
)

type Provider struct {
	// Delay between tokens, to make streaming visible.
	Delay time.Duration
}

func New() *Provider { return &Provider{Delay: 15 * time.Millisecond} }

func (p *Provider) Name() string { return "mock" }

func (p *Provider) Health(context.Context) error { return nil }

func (p *Provider) Models(context.Context) ([]core.Model, error) {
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

// Chat echoes the last user message back one word at a time. If the request
// offers tools and the prompt contains "call the tool", it emits a tool call
// instead, so that tool plumbing can be tested without a real provider.
func (p *Provider) Chat(ctx context.Context, req *core.Request) (core.Stream, error) {
	var last string
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == core.RoleUser {
			last = req.Messages[i].Text()
			break
		}
	}

	wantTool := len(req.Tools) > 0 && strings.Contains(strings.ToLower(last), "call the tool")

	streamCtx, cancel := context.WithCancel(ctx)
	stream, emit, finish := core.NewStream(streamCtx, cancel, nil)

	go func() {
		defer finish()
		if !emit(core.Event{Kind: core.EventStart, Model: req.Model}) {
			return
		}

		if wantTool {
			name := req.Tools[0].Name
			if !emit(core.Event{Kind: core.EventToolCallStart, Index: 0, ToolCallID: "call_mock_1", ToolName: name}) {
				return
			}
			for _, chunk := range []string{`{"que`, `ry":"`, last, `"}`} {
				if !emit(core.Event{Kind: core.EventToolCallDelta, Index: 0, ArgsDelta: chunk}) {
					return
				}
			}
			if !emit(core.Event{Kind: core.EventToolCallEnd, Index: 0, ToolCallID: "call_mock_1", ToolName: name}) {
				return
			}
			emit(core.Event{Kind: core.EventDone, StopReason: core.StopToolUse,
				Usage: core.Usage{InputTokens: len(last) / 4, OutputTokens: 8}})
			return
		}

		reply := "You said: " + last
		for i, word := range strings.Fields(reply) {
			text := word
			if i > 0 {
				text = " " + word
			}
			if !emit(core.Event{Kind: core.EventTextDelta, Text: text}) {
				return
			}
			select {
			case <-time.After(p.Delay):
			case <-streamCtx.Done():
				return
			}
		}

		usage := core.Usage{InputTokens: len(last) / 4, OutputTokens: len(reply) / 4}
		emit(core.Event{Kind: core.EventUsage, Usage: usage})
		emit(core.Event{Kind: core.EventDone, StopReason: core.StopEnd, Usage: usage})
	}()

	return stream, nil
}
