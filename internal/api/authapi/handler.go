// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/authapi/handler.go
// Purpose       : The handler that owns the sign-ins still in flight
// =============================================================================

// Package authapi exposes sign-in over HTTP, so that obtaining a credential
// needs nothing but a browser — no vendor CLI, no shell.
package authapi

import (
	// ===============================
	// standard library
	"fmt"
	"log"
	"net/http"
	"sync"
	"time"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/oauth"
	"github.com/idrak/subc/internal/provider"
)

// =============================================================================
//  sessionTTL - how long a started sign-in stays claimable
// =============================================================================

// sessionTTL bounds how long a started sign-in stays claimable. It matches the
// window the providers' own authorization codes stay valid.
const sessionTTL = 10 * time.Minute

// =============================================================================
//  Handler - serves the sign-in routes for the providers in the registry
// =============================================================================

// Handler serves the sign-in routes for every provider the registry holds.
type Handler struct {
	// ================================================
	// the providers a caller may sign in to; the server supplies it
	Registry *provider.Registry

	// ================================================
	// optional, so a handler built without one still serves every route
	Logger *log.Logger

	// ================================================
	// the callback goroutine and the routes both reach the map below, so
	// every read and write of it is taken under this lock
	mu sync.Mutex

	// ================================================
	// at most one sign-in per provider, because the provider's callback port
	// can only belong to one attempt at a time
	sessions map[string]*pending
}

// =============================================================================
//  pending - one sign-in that has been started but has not yet resolved
// =============================================================================

// pending is a sign-in that has been started and not yet resolved.
type pending struct {
	// ================================================
	// holds the provider's callback port until it is closed
	session *oauth.Session

	// ================================================
	// closed once the outcome is known, which is what a waiting caller reads
	done chan struct{}

	// ================================================
	// when the clock on sessionTTL started for this attempt
	started time.Time

	// Filled in once the flow resolves.
	err error
}

// =============================================================================
//  Register - wires the sign-in routes onto the server's mux
// =============================================================================

// Register attaches every sign-in route to mux.
func (h *Handler) Register(mux *http.ServeMux) {
	// ===============================
	// the page is the whole point of the package: a browser on its own is
	// enough to obtain a credential
	mux.HandleFunc("GET /auth", h.page)

	// ===============================
	// what the page and any script read to learn who is already signed in
	mux.HandleFunc("GET /auth/status", h.status)

	// ===============================
	// the two ends of a sign-in: begin one, then hand back the pasted code
	// for the flows that cannot use a loopback callback
	mux.HandleFunc("POST /auth/{provider}/start", h.start)
	mux.HandleFunc("POST /auth/{provider}/complete", h.complete)

	// ===============================
	// drops only what subc saved, never the vendor CLI's own login
	mux.HandleFunc("POST /auth/{provider}/logout", h.logout)

	// ===============================
	// a blocking read of the outcome, so a caller never has to poll hard
	mux.HandleFunc("GET /auth/{provider}/wait", h.wait)
}

// =============================================================================
//  Sessions - how many sign-ins are in flight
// =============================================================================

// Sessions reports how many sign-ins are in flight; used by tests.
func (h *Handler) Sessions() int {
	// ===============================
	// the map is shared with the callback goroutine, so even counting it
	// happens under the lock
	h.mu.Lock()
	defer h.mu.Unlock()

	// ===============================
	// return the value
	return len(h.sessions)
}

// =============================================================================
//  authenticator - the registry entry a sign-in route may act on
// =============================================================================

// authenticator looks up name and reports whether it can be signed in to.
func (h *Handler) authenticator(name string) (provider.Authenticator, provider.Provider, error) {
	// ===============================
	// a name nobody registered is the caller's mistake, not a server fault
	p, ok := h.Registry.Get(name)
	if !ok {
		return nil, nil, fmt.Errorf("no provider named %q", name)
	}

	// ===============================
	// a provider may exist yet carry its own credential, in which case there
	// is nothing here to sign in to
	auth, ok := p.(provider.Authenticator)
	if !ok {
		return nil, nil, fmt.Errorf("provider %q does not support signing in", name)
	}

	// ===============================
	// both views are returned: the sign-in half and the provider itself
	return auth, p, nil
}
