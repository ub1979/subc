// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/auth_status.go
// Purpose       : The sign-in state of one provider, as rendered to users
// =============================================================================

package provider

// =============================================================================
//  AuthStatus - what the status endpoint and the CLI render for one provider
// =============================================================================

// AuthStatus is a provider's sign-in state, for the status endpoint and CLI.
type AuthStatus struct {
	// ================================================
	// the routing prefix identifies the row; the display name is the vendor's
	// own wording, which only a provider with a sign-in flow can supply
	Provider    string `json:"provider"`
	DisplayName string `json:"display_name"`

	// ================================================
	// the single fact a user is looking for when they open the page
	SignedIn bool `json:"signed_in"`

	// ================================================
	// these are omitted rather than blank so a provider with no credential
	// concept does not render three empty fields
	Source  string `json:"source,omitempty"`
	Plan    string `json:"plan,omitempty"`
	Expires string `json:"expires,omitempty"`

	// ================================================
	// signing in is only offered where the provider can actually run a flow,
	// so a button is never shown that would do nothing
	CanSignIn bool `json:"can_sign_in"`

	// ================================================
	// a credential that could not be read is reported here rather than as a
	// failed request, because every other provider still has a status worth
	// showing
	Error string `json:"error,omitempty"`
}
