// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/authapi/logout.go
// Purpose       : Dropping the credential subc holds for one provider
// =============================================================================

package authapi

import (
	// ===============================
	// standard library
	"net/http"
)

// =============================================================================
//  logout - forgets what subc saved for one provider
// =============================================================================

// logout removes the credential subc stored for the named provider.
func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	// ===============================
	// signing out of a provider nobody registered is a 404, not a silent
	// success that would leave the user believing something happened
	name := r.PathValue("provider")
	auth, _, err := h.authenticator(name)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}

	// ===============================
	// this drops only what subc wrote; a vendor CLI's own login lives
	// elsewhere and is left alone
	if err := auth.Forget(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	// ===============================
	// the reply mirrors a sign-in, so the page can act on one shape
	h.logf("signed out of %s", name)
	writeJSON(w, http.StatusOK, map[string]any{"signed_in": false, "provider": name})
}
