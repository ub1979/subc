// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/status.go
// Purpose       : Reports a provider's sign-in state without a network call
// =============================================================================

package provider

import (
	// ===============================
	// standard library
	"context"
	"errors"
	"time"

	// ===============================
	// own packages
	"github.com/idrak/subc/internal/credstore"
)

// =============================================================================
//  Status - one provider's sign-in state, cheap enough for every page load
// =============================================================================

// Status describes one provider's sign-in state. It never performs a refresh
// or a network call, so it is safe to call on every page load.
func Status(p Provider) AuthStatus {
	// ===============================
	// the routing prefix is the only name every provider is guaranteed to
	// have, so it stands in until a nicer one turns up below
	st := AuthStatus{Provider: p.Name(), DisplayName: p.Name()}

	// ===============================
	// a provider with a sign-in flow knows the vendor's own wording for
	// itself, and is the only kind we may offer a sign-in button for
	auth, canAuth := p.(Authenticator)
	if canAuth {
		if d := auth.AuthDescriptor(); d != nil {
			st.CanSignIn = true
			st.DisplayName = d.DisplayName
		}
	}

	// ===============================
	// with no credential to inspect there is nothing to report but whether
	// the provider says it can work
	peeker, ok := p.(Peeker)
	if !ok {
		// Providers with no credential concept (mock, subprocess) are ready or
		// not on their own terms.
		if err := p.Health(context.Background()); err != nil {
			st.Error = err.Error()
		} else {
			st.SignedIn = true
		}
		return st
	}

	// ===============================
	// a missing credential is the ordinary "not signed in yet" case and must
	// not be shown as a fault; anything else is a real problem worth surfacing
	tok, err := peeker.PeekCredential()
	if err != nil {
		if !errors.Is(err, credstore.ErrNotFound) {
			st.Error = err.Error()
		}
		return st
	}

	// ===============================
	// a stored token with no access token is a half-written credential, which
	// counts as not signed in
	st.SignedIn = tok.AccessToken != ""
	st.Plan = tok.Plan

	// ===============================
	// UTC and RFC 3339 so the value means the same thing to a browser, a
	// terminal and a log wherever the user is
	if !tok.Expires.IsZero() {
		st.Expires = tok.Expires.UTC().Format(time.RFC3339)
	}

	// ===============================
	// only a provider that manages its own credential can say where the one
	// in use came from
	if canAuth {
		st.Source = auth.CredentialSource()
	}
	return st
}
