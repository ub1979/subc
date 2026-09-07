// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/authapi/login.go
// Purpose       : How a sign-in is carried from start to a saved credential
// =============================================================================

package authapi

import (
	// ===============================
	// standard library
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/oauth"
	"github.com/idrak/subc/internal/provider"
)

// =============================================================================
//  start - opens a sign-in and hands the caller the authorization URL
// =============================================================================

// start begins a sign-in for the named provider.
func (h *Handler) start(w http.ResponseWriter, r *http.Request) {
	// ================================================
	// deciding whether this provider can be signed in to at all
	// ================================================

	// ===============================
	// the provider name comes from the path, so an unknown one is a 404
	// rather than a server fault
	name := r.PathValue("provider")
	auth, _, err := h.authenticator(name)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}

	// ===============================
	// a nil descriptor means the provider carries its own credential, so
	// there is no interactive flow to offer
	desc := auth.AuthDescriptor()
	if desc == nil {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("%s does not need an interactive sign-in", name))
		return
	}

	// ================================================
	// reading which of the two flows the caller wants
	// ================================================

	// ===============================
	// manual is the paste-the-code flow, for a machine whose browser cannot
	// reach the loopback callback
	var body struct {
		Manual bool `json:"manual"`
	}

	// ===============================
	// an unreadable or absent body simply means the default flow, and the
	// reader is capped so a hostile client cannot make us buffer forever
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body)

	// ================================================
	// clearing the way for this attempt
	// ================================================

	h.mu.Lock()

	// ===============================
	// the map is built on first use, so a zero Handler still works
	if h.sessions == nil {
		h.sessions = map[string]*pending{}
	}

	// Starting again replaces any earlier attempt, so a user who closed the
	// tab is not locked out by their own abandoned session holding the port.
	if old, ok := h.sessions[name]; ok {
		old.session.Close()
		delete(h.sessions, name)
	}
	h.mu.Unlock()

	// ================================================
	// opening the flow and remembering it
	// ================================================

	// ===============================
	// the port is fixed by the vendor's registration, so a conflict here
	// means something else already holds it
	sess, err := oauth.Start(desc, body.Manual)
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}

	// ===============================
	// recorded under the provider name so complete and wait can find it
	p := &pending{session: sess, done: make(chan struct{}), started: time.Now()}
	h.mu.Lock()
	h.sessions[name] = p
	h.mu.Unlock()

	// For the loopback flow, wait for the callback in the background so the
	// browser tab that started this does not have to stay open.
	if !body.Manual {
		go h.await(name, p, auth)
	}

	// ===============================
	// everything the caller needs to send the user onward: where to go, what
	// to expect there, and how long the attempt stays claimable
	writeJSON(w, http.StatusOK, map[string]any{
		"provider":     name,
		"display_name": desc.DisplayName,
		"auth_url":     sess.AuthURL,
		"manual":       body.Manual,
		"hint":         desc.Hint,
		"expires_in":   int(sessionTTL.Seconds()),
	})
}

// =============================================================================
//  await - watches the loopback callback on behalf of a closed browser tab
// =============================================================================

// await waits for the provider's callback and saves the credential it yields.
func (h *Handler) await(name string, p *pending, auth provider.Authenticator) {
	// ===============================
	// closing done is the only signal a waiting caller gets, so it happens
	// on every path out of here
	defer close(p.done)

	// ===============================
	// the wait outlives the request that started it, which is why the
	// background context is right here; sessionTTL is what bounds it
	tok, err := p.session.Wait(context.Background(), sessionTTL)
	if err != nil {
		p.err = err
		h.logf("sign-in for %s failed: %v", name, err)
		return
	}

	// ===============================
	// the user did sign in, so a storage failure is reported in those terms
	// rather than as a failed sign-in
	if err := auth.SaveToken(tok); err != nil {
		p.err = fmt.Errorf("signed in, but the credential could not be saved: %w", err)
		h.logf("saving %s credential: %v", name, err)
		return
	}

	// ===============================
	// the operator's record that this machine now holds a credential
	h.logf("signed in to %s", name)
}

// =============================================================================
//  wait - blocks a caller until the started sign-in resolves
// =============================================================================

// wait lets a client block until a started sign-in resolves, so a CLI or a
// page can show the outcome without polling hard.
func (h *Handler) wait(w http.ResponseWriter, r *http.Request) {
	// ===============================
	// only a sign-in that was started can be waited on
	name := r.PathValue("provider")

	// ===============================
	// looked up under the lock because await runs concurrently with this
	h.mu.Lock()
	p, ok := h.sessions[name]
	h.mu.Unlock()
	if !ok {
		writeErr(w, http.StatusNotFound, "no sign-in is in progress for "+name)
		return
	}

	select {
	// ================================================
	// the flow resolved, one way or the other
	// ================================================
	case <-p.done:
		// ===============================
		// the attempt is spent either way, so it stops holding the port
		h.mu.Lock()
		delete(h.sessions, name)
		h.mu.Unlock()

		// ===============================
		// await recorded why it failed, and that reason is what the user
		// needs to read
		if p.err != nil {
			writeErr(w, http.StatusBadRequest, p.err.Error())
			return
		}

		// ===============================
		// the page reloads on this, so it only has to say that it worked
		writeJSON(w, http.StatusOK, map[string]any{"signed_in": true, "provider": name})

	// ================================================
	// the caller gave up; the sign-in itself is left running for the next
	// caller to collect
	// ================================================
	case <-r.Context().Done():
		return

	// ================================================
	// past the window the provider's own code stays valid, so waiting any
	// longer cannot succeed
	// ================================================
	case <-time.After(sessionTTL):
		writeErr(w, http.StatusRequestTimeout, "timed out waiting for sign-in to complete")
	}
}

// =============================================================================
//  complete - finishes the flow where the user pastes the code back
// =============================================================================

// complete finishes a paste-the-code flow.
func (h *Handler) complete(w http.ResponseWriter, r *http.Request) {
	// ===============================
	// the same lookup start made, because a caller can reach this route
	// directly with any name
	name := r.PathValue("provider")
	auth, _, err := h.authenticator(name)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}

	// ===============================
	// the code the user copied out of the provider's page; without it there
	// is nothing to exchange, so an unreadable body is refused
	var body struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "could not parse request body")
		return
	}

	// ===============================
	// the attempt is taken out of the map before it is used, so one pasted
	// code can only ever be redeemed once
	h.mu.Lock()
	p, ok := h.sessions[name]
	if ok {
		delete(h.sessions, name)
	}
	h.mu.Unlock()
	if !ok {
		writeErr(w, http.StatusNotFound, "no sign-in is in progress for "+name+"; start one first")
		return
	}

	// ===============================
	// a mistyped or expired code is the user's to fix, so it comes back as a
	// bad request carrying the provider's own wording
	tok, err := p.session.Complete(r.Context(), body.Code)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	// ===============================
	// the sign-in itself worked, so a storage failure is ours to own and is
	// reported as such
	if err := auth.SaveToken(tok); err != nil {
		writeErr(w, http.StatusInternalServerError, "signed in, but the credential could not be saved: "+err.Error())
		return
	}

	// ===============================
	// same outcome and same shape as the loopback flow, so a caller need not
	// care which flow it used
	h.logf("signed in to %s", name)
	writeJSON(w, http.StatusOK, map[string]any{"signed_in": true, "provider": name})
}
