// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/provider.go
// Purpose       : The adapter contract every upstream subscription implements
// =============================================================================

// Package provider defines the adapter contract and the registry that routes
// a caller-facing model name to the adapter that can serve it.
package provider

import (
	// ===============================
	// standard library
	"context"

	// ===============================
	// own packages
	"github.com/idrak/subc/internal/core"
)

// =============================================================================
//  Provider - one upstream subscription, reached through its own credentials
// =============================================================================

// Provider is one upstream subscription, e.g. a ChatGPT plan reached through
// the Codex credentials, or a Claude plan reached through Claude Code's.
type Provider interface {
	// ================================================
	// the prefix a caller can put in front of a model name to pin the route
	// to this upstream

	// Name is the short routing prefix, e.g. "codex".
	Name() string

	// ================================================
	// the catalogue is on the hot path of /v1/models, so an implementation
	// that reaches upstream on every call would make listing cost a request

	// Models lists what this provider can serve right now. Implementations
	// should be cheap and cached; the server calls this on every /v1/models.
	Models(ctx context.Context) ([]core.Model, error)

	// ================================================
	// returning fast is what lets the HTTP handler start writing the
	// response before the upstream has said anything

	// Chat starts a turn. It must return promptly; upstream work belongs on a
	// goroutine feeding the returned stream. Setup failures may be returned
	// either as an error or as an already-failed stream.
	Chat(ctx context.Context, req *core.Request) (core.Stream, error)

	// ================================================
	// health is polled by the status surfaces, so an implementation that
	// billed a turn would charge the user for looking at a dashboard

	// Health reports whether credentials are present and usable. It must not
	// spend a token of the user's quota.
	Health(ctx context.Context) error
}
