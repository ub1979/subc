// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/authapi/page.go
// Purpose       : Rendering the sign-in screen from the providers' status
// =============================================================================

package authapi

import (
	// ===============================
	// standard library
	"net/http"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/credstore"
	"github.com/idrak/subc/internal/provider"
)

// =============================================================================
//  CredentialsPath - the store location the page tells the user about
// =============================================================================

// CredentialsPath is shown on the page so the user knows what to back up or
// delete. It is set by the server when building the handler.
var CredentialsPath = credstore.SubcStorePath("")

// =============================================================================
//  provStatus - one provider as the template needs to see it
// =============================================================================

// provStatus is the view of a provider that the sign-in page renders.
type provStatus struct {
	// ================================================
	// the name the routes are keyed by, which the buttons send back
	Name string

	// ================================================
	// the vendor's own wording, which is what the user recognises
	Display string

	// ================================================
	// decides whether the row offers Connect or Sign out
	SignedIn bool

	// ================================================
	// a provider carrying its own credential offers no button at all
	CanSignIn bool

	// ================================================
	// the one line under the name, already resolved to plain words
	Detail string
}

// =============================================================================
//  page - renders the sign-in screen
// =============================================================================

// page renders the sign-in screen. It is deliberately one self-contained file
// with no external assets: this server must work on a machine with no network
// access to anything but the providers themselves.
func (h *Handler) page(w http.ResponseWriter, r *http.Request) {
	// ===============================
	// declared before any body is written, so the browser renders the markup
	// instead of showing it
	w.Header().Set("Content-Type", "text/html; charset=utf-8")

	// ===============================
	// the page shows two things: who is signed in, and where the credentials
	// it writes actually live
	data := struct {
		Providers []provStatus
		CredPath  string
	}{
		Providers: toView(h.statuses()),
		CredPath:  CredentialsPath,
	}

	// ===============================
	// the status line is already sent by the time a template error surfaces,
	// so the only useful place left to report it is the log
	if err := pageTmpl.Execute(w, data); err != nil {
		h.logf("rendering sign-in page: %v", err)
	}
}

// =============================================================================
//  toView - turns provider status into the words the page shows
// =============================================================================

// toView converts each provider's status into its rendered form.
func toView(in []provider.AuthStatus) []provStatus {
	// ===============================
	// one row per provider, so the length is known up front
	out := make([]provStatus, 0, len(in))

	for _, s := range in {
		// ===============================
		// the fields the page reads straight through, unchanged
		v := provStatus{
			Name:      s.Provider,
			Display:   s.DisplayName,
			SignedIn:  s.SignedIn,
			CanSignIn: s.CanSignIn,
		}

		// ================================================
		// the detail line: the most useful thing we can say about this
		// provider right now, in the order that matters to the user
		// ================================================
		switch {
		// ===============================
		// a broken credential is worth more than a plan name, so it wins
		case s.Error != "":
			v.Detail = s.Error

		// ===============================
		// the plan is what tells the user which models this account reaches
		case s.SignedIn && s.Plan != "":
			v.Detail = "plan: " + s.Plan

		// ===============================
		// with no plan to show, where the credential came from is the next
		// most useful fact
		case s.SignedIn:
			v.Detail = s.Source

		// ===============================
		// an invitation to press Connect
		case s.CanSignIn:
			v.Detail = "not signed in"

		// ===============================
		// the provider carries its own credential, so the empty row is
		// correct rather than a missing sign-in
		default:
			v.Detail = "no sign-in needed"
		}

		// ===============================
		// the row is complete and joins the list in registry order
		out = append(out, v)
	}

	// ===============================
	// return the value
	return out
}
