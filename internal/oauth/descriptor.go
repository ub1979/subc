// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/oauth/descriptor.go
// Purpose       : Per-provider description of one vendor sign-in flow
// =============================================================================

package oauth

import (
	// ===============================
	// standard library
	"fmt"
	"net/url"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/credstore"
)

// =============================================================================
//  Descriptor - one vendor's sign-in flow, as that vendor registered it
// =============================================================================

// Descriptor describes one provider's sign-in flow. The client id and the
// redirect URI are the vendor's public client registration: the redirect must
// match what they registered exactly, which is why the callback port is fixed
// rather than chosen at random.
type Descriptor struct {
	// ================================================
	// Provider keys the credential store; DisplayName is the half a person
	// ever reads, so it is the one that belongs in an error message
	Provider    string
	DisplayName string

	// ================================================
	// the vendor's public client registration, copied from their CLI; none
	// of it is secret, which is why PKCE and not a client secret is what
	// proves the exchange
	ClientID     string
	AuthorizeURL string
	TokenURL     string

	// ================================================
	// the vendor compares this string against the one they registered, so it
	// travels unchanged into both requests rather than being rebuilt

	// Redirect is the redirect_uri sent in the authorization request and the
	// token exchange. Its host and port determine where we listen.
	Redirect string

	// ================================================
	// without this a machine with no browser to redirect back to cannot sign
	// in at all

	// ManualRedirect, when set, is used for the paste-the-code fallback, where
	// the provider displays the code instead of calling back.
	ManualRedirect string

	// ================================================
	// joined with single spaces into one scope parameter, which is the form
	// the authorization endpoint expects
	Scopes []string

	// ================================================
	// some vendors gate the flow on a parameter of their own invention, so
	// the descriptor carries them and the engine stays vendor-neutral

	// ExtraAuth are additional query parameters on the authorization URL.
	ExtraAuth map[string]string

	// ================================================
	// only the first guess: the exchange retries in the other encoding when
	// the endpoint rejects the format itself

	// FormEncoded selects application/x-www-form-urlencoded for the token
	// exchange; the default is JSON.
	FormEncoded bool

	// ================================================
	// left nil by providers whose response has the conventional shape, which
	// ParseStandardToken already reads

	// ParseToken converts a successful token response into a Token. Providers
	// put the useful metadata in different places, so each supplies its own.
	ParseToken func([]byte) (credstore.Token, error)

	// ================================================
	// this changes where the state value is found, never whether it is
	// checked; the pasted state still has to match

	// SplitFragmentState handles providers whose pasted code arrives as
	// "code#state" rather than as separate fields.
	SplitFragmentState bool

	// ================================================
	// the last moment to tell the user what to expect, before focus moves to
	// a browser window

	// Hint is shown to the user before the browser opens.
	Hint string
}

// =============================================================================
//  Descriptor.callbackAddr - the local address the vendor's redirect lands on
// =============================================================================

// callbackAddr derives the listen address from the redirect URI.
func (d *Descriptor) callbackAddr() (string, string, error) {
	// ===============================
	// a malformed registration is a configuration fault worth naming here,
	// rather than a confusing failure once the browser is already open
	u, err := url.Parse(d.Redirect)
	if err != nil {
		return "", "", fmt.Errorf("invalid redirect URI %q: %w", d.Redirect, err)
	}

	// ===============================
	// with no port there is nothing to bind, and the browser would be sent to
	// whatever happens to answer on the scheme's default port
	port := u.Port()
	if port == "" {
		return "", "", fmt.Errorf("redirect URI %q has no port; a loopback callback needs one", d.Redirect)
	}

	// ===============================
	// a registration that names only host and port still has to route to a
	// handler, and the root is where such a redirect arrives
	path := u.Path
	if path == "" {
		path = "/"
	}

	// ===============================
	// Always bind loopback explicitly, whatever the URI says the host is.
	return "127.0.0.1:" + port, path, nil
}
