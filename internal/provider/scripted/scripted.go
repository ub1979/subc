// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/scripted/scripted.go
// Purpose       : A provider that replays fixed events and records the request
// =============================================================================

// Package scripted is a test double for provider.Provider. Where the mock
// provider invents a plausible answer, this one replays exactly the events it
// was given and keeps the canonical request it received, so a test can assert
// on both halves of an API surface's translation: what went in, what came out.
package scripted

import (
	// ===============================
	// standard library
	"context"
	"sync"

	// ===============================
	// own packages
	"github.com/idrak/subc/internal/core"
)

// =============================================================================
//  Provider - replays Events, or fails with Err, and remembers the last request
// =============================================================================

// Provider is safe for concurrent use; the handler goroutine writes the
// captured request while the test goroutine reads it.
type Provider struct {
	// ================================================
	// what to do
	Events []core.Event // replayed in order after the start event
	Err    error        // when set, Chat fails up front with this

	// ================================================
	// what was seen
	mu   sync.Mutex
	last *core.Request
}

// =============================================================================
//  Last - the canonical request the surface produced
// =============================================================================

// Last returns the most recent request passed to Chat, or nil if none was.
func (p *Provider) Last() *core.Request {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.last
}

// =============================================================================
//  provider.Provider - the contract, satisfied minimally
// =============================================================================

// Name is the routing prefix: tests address the model as "scripted/echo".
func (p *Provider) Name() string { return "scripted" }

// Health always passes; there is no credential to check.
func (p *Provider) Health(context.Context) error { return nil }

// Models lists one model with tool and vision capability.
func (p *Provider) Models(context.Context) ([]core.Model, error) {
	return []core.Model{{
		ID: "echo", Provider: "scripted", UpstreamID: "echo", Family: "test",
		ContextLen: 1000, Capabilities: []string{"tools", "vision"},
	}}, nil
}

// Chat records the request, then streams the scripted events.
func (p *Provider) Chat(ctx context.Context, req *core.Request) (core.Stream, error) {
	// ===============================
	// a copy, so a handler that later mutates its request cannot change what
	// the test sees
	cp := *req
	p.mu.Lock()
	p.last = &cp
	p.mu.Unlock()

	if p.Err != nil {
		return nil, p.Err
	}

	streamCtx, cancel := context.WithCancel(ctx)
	stream, emit, finish := core.NewStream(streamCtx, cancel, nil)
	go func() {
		defer finish()
		if !emit(core.Event{Kind: core.EventStart, Model: req.Model}) {
			return
		}
		for _, ev := range p.Events {
			if !emit(ev) {
				return
			}
		}
	}()
	return stream, nil
}
