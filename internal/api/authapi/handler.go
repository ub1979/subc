// Package authapi exposes sign-in over HTTP, so that obtaining a credential
// needs nothing but a browser — no vendor CLI, no shell.
package authapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/idrak/subc/internal/credstore"
	"github.com/idrak/subc/internal/oauth"
	"github.com/idrak/subc/internal/provider"
)

// sessionTTL bounds how long a started sign-in stays claimable. It matches the
// window the providers' own authorization codes stay valid.
const sessionTTL = 10 * time.Minute

type Handler struct {
	Registry *provider.Registry
	Logger   *log.Logger

	mu       sync.Mutex
	sessions map[string]*pending
}

type pending struct {
	session *oauth.Session
	done    chan struct{}
	started time.Time

	// Filled in once the flow resolves.
	err error
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /auth", h.page)
	mux.HandleFunc("GET /auth/status", h.status)
	mux.HandleFunc("POST /auth/{provider}/start", h.start)
	mux.HandleFunc("POST /auth/{provider}/complete", h.complete)
	mux.HandleFunc("POST /auth/{provider}/logout", h.logout)
	mux.HandleFunc("GET /auth/{provider}/wait", h.wait)
}

// ---- status ----

func (h *Handler) statuses() []provider.AuthStatus {
	out := []provider.AuthStatus{}
	for _, p := range h.Registry.Providers() {
		out = append(out, provider.Status(p))
	}
	return out
}

func (h *Handler) status(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"providers": h.statuses()})
}

// ---- start ----

func (h *Handler) start(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("provider")
	auth, _, err := h.authenticator(name)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	desc := auth.AuthDescriptor()
	if desc == nil {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("%s does not need an interactive sign-in", name))
		return
	}

	var body struct {
		Manual bool `json:"manual"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body)

	h.mu.Lock()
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

	sess, err := oauth.Start(desc, body.Manual)
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}

	p := &pending{session: sess, done: make(chan struct{}), started: time.Now()}
	h.mu.Lock()
	h.sessions[name] = p
	h.mu.Unlock()

	// For the loopback flow, wait for the callback in the background so the
	// browser tab that started this does not have to stay open.
	if !body.Manual {
		go h.await(name, p, auth)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"provider":     name,
		"display_name": desc.DisplayName,
		"auth_url":     sess.AuthURL,
		"manual":       body.Manual,
		"hint":         desc.Hint,
		"expires_in":   int(sessionTTL.Seconds()),
	})
}

func (h *Handler) await(name string, p *pending, auth provider.Authenticator) {
	defer close(p.done)

	tok, err := p.session.Wait(context.Background(), sessionTTL)
	if err != nil {
		p.err = err
		h.logf("sign-in for %s failed: %v", name, err)
		return
	}
	if err := auth.SaveToken(tok); err != nil {
		p.err = fmt.Errorf("signed in, but the credential could not be saved: %w", err)
		h.logf("saving %s credential: %v", name, err)
		return
	}
	h.logf("signed in to %s", name)
}

// wait lets a client block until a started sign-in resolves, so a CLI or a
// page can show the outcome without polling hard.
func (h *Handler) wait(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("provider")

	h.mu.Lock()
	p, ok := h.sessions[name]
	h.mu.Unlock()
	if !ok {
		writeErr(w, http.StatusNotFound, "no sign-in is in progress for "+name)
		return
	}

	select {
	case <-p.done:
		h.mu.Lock()
		delete(h.sessions, name)
		h.mu.Unlock()
		if p.err != nil {
			writeErr(w, http.StatusBadRequest, p.err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"signed_in": true, "provider": name})
	case <-r.Context().Done():
		return
	case <-time.After(sessionTTL):
		writeErr(w, http.StatusRequestTimeout, "timed out waiting for sign-in to complete")
	}
}

// complete finishes a paste-the-code flow.
func (h *Handler) complete(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("provider")
	auth, _, err := h.authenticator(name)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}

	var body struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "could not parse request body")
		return
	}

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

	tok, err := p.session.Complete(r.Context(), body.Code)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := auth.SaveToken(tok); err != nil {
		writeErr(w, http.StatusInternalServerError, "signed in, but the credential could not be saved: "+err.Error())
		return
	}
	h.logf("signed in to %s", name)
	writeJSON(w, http.StatusOK, map[string]any{"signed_in": true, "provider": name})
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("provider")
	auth, _, err := h.authenticator(name)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	if err := auth.Forget(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	h.logf("signed out of %s", name)
	writeJSON(w, http.StatusOK, map[string]any{"signed_in": false, "provider": name})
}

func (h *Handler) authenticator(name string) (provider.Authenticator, provider.Provider, error) {
	p, ok := h.Registry.Get(name)
	if !ok {
		return nil, nil, fmt.Errorf("no provider named %q", name)
	}
	auth, ok := p.(provider.Authenticator)
	if !ok {
		return nil, nil, fmt.Errorf("provider %q does not support signing in", name)
	}
	return auth, p, nil
}

// Sessions reports how many sign-ins are in flight; used by tests.
func (h *Handler) Sessions() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.sessions)
}

// CredentialsPath is shown on the page so the user knows what to back up or
// delete. It is set by the server when building the handler.
var CredentialsPath = credstore.SubcStorePath("")

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

func (h *Handler) logf(format string, a ...any) {
	if h.Logger != nil {
		h.Logger.Printf(format, a...)
	}
}
