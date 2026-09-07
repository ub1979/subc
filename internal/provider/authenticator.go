// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/authenticator.go
// Purpose       : The optional contract for a provider that signs the user in
// =============================================================================

package provider

import (
	// ===============================
	// own packages
	"github.com/idrak/subc/internal/credstore"
	"github.com/idrak/subc/internal/oauth"
)

// =============================================================================
//  Authenticator - a provider that owns its sign-in rather than borrowing one
// =============================================================================

// Authenticator is implemented by providers that can sign the user in
// themselves, rather than relying on a vendor CLI having done it.
type Authenticator interface {
	// ================================================
	// a nil descriptor is how a provider says it has nothing interactive to
	// offer, which is what the UI keys off to hide a sign-in button

	// AuthDescriptor describes the sign-in flow, or nil if this provider needs
	// no interactive sign-in (an API key, say).
	AuthDescriptor() *oauth.Descriptor

	// ================================================
	// the running server must pick the new credential up without a restart,
	// or the user signs in and the next request still fails

	// SaveToken persists a credential obtained from that flow and makes the
	// running server use it immediately.
	SaveToken(credstore.Token) error

	// ================================================
	// signing out here must never log the user out of their vendor CLI, which
	// is a separate session this process does not own

	// Forget removes the credential this server owns. It never touches a
	// vendor CLI's own files.
	Forget() error

	// ================================================
	// the user needs to know whether the token in play is the one they gave
	// this server or one picked up from a CLI on disk

	// CredentialSource describes where the credential in use came from, for
	// display. It is empty when there is none.
	CredentialSource() string
}
