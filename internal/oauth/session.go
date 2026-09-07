// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/oauth/session.go
// Purpose       : One in-flight sign-in, from authorization URL to callback
// =============================================================================

package oauth

import (
	// ===============================
	// standard library
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/credstore"
)

// =============================================================================
//  Session - the state one sign-in attempt has to carry to completion
// =============================================================================

// Session is one in-flight sign-in.
type Session struct {
	// ================================================
	// every vendor difference is read back out of the descriptor, so the
	// session itself stays the same for all providers
	Desc *Descriptor

	// ================================================
	// built once at Start, so the caller can print it even on a machine
	// where no browser will open

	// AuthURL is what the user must open.
	AuthURL string

	// ================================================
	// fixed for the life of the session: Wait and Complete each refuse the
	// other's mode rather than half-running the wrong flow

	// Manual is true when there is no local callback and the user pastes the
	// code back instead.
	Manual bool

	// ================================================
	// the vendor's authorization code has a short life of its own, so how
	// long the user has been away is worth knowing

	// Started is when the flow began, for expiry.
	Started time.Time

	// ================================================
	// the two secrets of the flow: the verifier proves the exchange came from
	// the process that started it, the state proves the callback did
	pkce  PKCE
	state string

	// ================================================
	// kept so Close can tear the one-shot callback server down from whatever
	// goroutine cancels the sign-in
	srv      *http.Server
	listener net.Listener

	// ================================================
	// result is buffered so the callback handler never blocks on a waiter
	// that has already given up, and the two Onces make a repeated finish or
	// a repeated Close harmless
	once      sync.Once
	closeOnce sync.Once
	result    chan outcome
}

// =============================================================================
//  outcome - what the callback handler hands back to whoever is waiting
// =============================================================================

type outcome struct {
	// ================================================
	// exactly one of the two is set: a code to exchange, or the reason there
	// will not be one
	code string
	err  error
}

// =============================================================================
//  Start - opens a sign-in and returns the URL the user has to visit
// =============================================================================

// Start begins a sign-in. When manual is false it binds the provider's
// registered callback port, which fails fast if a vendor CLI is mid-login on
// the same port — better than a browser redirect that lands nowhere.
func Start(d *Descriptor, manual bool) (*Session, error) {
	// ===============================
	// an incomplete descriptor would otherwise surface at the token endpoint,
	// long after the user has been sent to a browser, in a message that names
	// nothing they can act on
	if d.ClientID == "" || d.AuthorizeURL == "" || d.TokenURL == "" {
		return nil, fmt.Errorf("provider %q has an incomplete sign-in descriptor", d.Provider)
	}

	// ================================================
	// fresh secrets per attempt; reusing either across sign-ins would let an
	// old callback or an old code complete a new flow
	// ===============================
	// entropy failure is not recoverable here, so it is reported rather than
	// carried forward as a weak verifier
	pkce, err := NewPKCE()
	if err != nil {
		return nil, err
	}
	state, err := NewState()
	if err != nil {
		return nil, err
	}

	// ===============================
	// the session owns the secrets from here on; nothing outside this package
	// can reach the verifier
	s := &Session{
		Desc:    d,
		Manual:  manual,
		Started: time.Now(),
		pkce:    pkce,
		state:   state,
		result:  make(chan outcome, 1),
	}

	// ================================================
	// the two ways the code can come back: the vendor redirects to a port we
	// are listening on, or the user copies it out of the browser by hand
	redirect := d.Redirect
	if manual {
		// ===============================
		// not every vendor offers a display-the-code page, and pretending
		// otherwise would send the user somewhere that never shows a code
		if d.ManualRedirect == "" {
			return nil, fmt.Errorf("%s does not support pasting the code back; a browser on this machine is required", d.DisplayName)
		}
		redirect = d.ManualRedirect
	} else {
		// ===============================
		// the port is not ours to pick; it comes from the vendor's registered
		// redirect
		addr, path, err := d.callbackAddr()
		if err != nil {
			return nil, err
		}

		// ===============================
		// binding before the browser opens is what turns a busy port into an
		// error the user can fix, instead of a redirect that lands on
		// whatever else is holding the port
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			return nil, fmt.Errorf("could not listen on %s for the sign-in callback: %w\n"+
				"This port is fixed by %s's registration. Close whatever is using it "+
				"(often a vendor CLI mid-login) and try again.", addr, err, d.DisplayName)
		}
		s.listener = ln
		s.serve(path)
	}

	// ===============================
	// the URL has to name the same redirect the code will come back through,
	// because the vendor compares the two at the token exchange
	s.AuthURL = s.buildAuthURL(redirect)
	return s, nil
}

// =============================================================================
//  Session.buildAuthURL - the authorization request, expressed as a URL
// =============================================================================

func (s *Session) buildAuthURL(redirect string) string {
	// ================================================
	// the standard half of the request, which every provider here accepts
	// ===============================
	// authorization code is the only response type this package completes
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", s.Desc.ClientID)
	q.Set("redirect_uri", redirect)

	// ===============================
	// state is what the callback is checked against; it is the only thing
	// tying the response back to this request
	q.Set("state", s.state)

	// ===============================
	// only the challenge goes in the URL — the verifier stays in this process
	// until the exchange, which is the whole point of PKCE for a public
	// client
	q.Set("code_challenge", s.pkce.Challenge)
	q.Set("code_challenge_method", s.pkce.Method)

	// ===============================
	// an empty scope parameter reads differently from an absent one to some
	// providers, so it is sent only when there is something to ask for
	if len(s.Desc.Scopes) > 0 {
		q.Set("scope", strings.Join(s.Desc.Scopes, " "))
	}

	// ================================================
	// the vendor-specific half
	// ===============================
	// set last so a provider can override a default this package chose
	for k, v := range s.Desc.ExtraAuth {
		q.Set(k, v)
	}

	// ===============================
	// some registered authorize endpoints already carry query parameters of
	// their own, and appending a second "?" would break them
	sep := "?"
	if strings.Contains(s.Desc.AuthorizeURL, "?") {
		sep = "&"
	}
	return s.Desc.AuthorizeURL + sep + q.Encode()
}

// =============================================================================
//  Session.serve - the one-shot listener the vendor redirects the browser to
// =============================================================================

// serve runs the one-shot callback listener.
func (s *Session) serve(path string) {
	// ===============================
	// only the registered callback path is answered; anything else is not
	// this flow
	mux := http.NewServeMux()
	mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()

		// ================================================
		// a refusal the provider reports itself
		// ===============================
		// the provider's own wording says why far better than a timeout
		// would, so it is surfaced rather than swallowed
		if e := q.Get("error"); e != "" {
			desc := q.Get("error_description")
			if desc == "" {
				desc = e
			}
			s.finish(outcome{err: fmt.Errorf("%s refused the sign-in: %s", s.Desc.DisplayName, desc)})
			writePage(w, http.StatusBadRequest, "Sign-in refused", desc)
			return
		}

		// ================================================
		// the security check this whole listener exists for
		// ===============================
		// A mismatched state means this callback did not come from the request
		// we started. Refusing it is the entire point of the parameter.
		if got := q.Get("state"); got != s.state {
			s.finish(outcome{err: errors.New("sign-in callback carried an unexpected state value and was rejected")})
			writePage(w, http.StatusBadRequest, "Sign-in rejected",
				"The response did not match the request this server started. Nothing was saved. Please try again.")
			return
		}

		// ===============================
		// a callback with the right state but no code is a flow that stopped
		// halfway, and there is nothing left to exchange
		code := q.Get("code")
		if code == "" {
			s.finish(outcome{err: errors.New("sign-in callback carried no authorization code")})
			writePage(w, http.StatusBadRequest, "Sign-in incomplete", "No authorization code was returned.")
			return
		}

		// ===============================
		// the waiter does the exchange; the browser only needs to be told it
		// can go away
		s.finish(outcome{code: code})
		writePage(w, http.StatusOK, "Signed in",
			"You can close this tab and go back to subc.")
	})

	// ===============================
	// a header timeout keeps a connection that never finishes its request
	// from holding the port past the sign-in
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	ln := s.listener
	s.srv = srv

	// ===============================
	// Capture both locally: Close may run concurrently and clear the fields.
	go func() { _ = srv.Serve(ln) }()
}

// =============================================================================
//  Session.finish - records the first outcome and ignores every later one
// =============================================================================

func (s *Session) finish(o outcome) {
	// ===============================
	// a reloaded callback tab, or a Close racing a live callback, must not
	// overwrite the answer already on its way to the waiter
	s.once.Do(func() { s.result <- o })
}

// =============================================================================
//  Session.Wait - blocks until the browser comes back, or gives up saying why
// =============================================================================

// Wait blocks until the callback arrives, the context is cancelled, or the
// flow times out. It always releases the listener.
func (s *Session) Wait(ctx context.Context, timeout time.Duration) (credstore.Token, error) {
	// ===============================
	// the vendor's port stays held until this returns, on every path out
	defer s.Close()

	// ===============================
	// there is no listener in a paste-the-code flow, so waiting here would
	// block until the timeout and tell the caller nothing
	if s.Manual {
		return credstore.Token{}, errors.New("this session is a paste-the-code flow; call Complete with the code instead")
	}

	// ===============================
	// a person signing in has to read a consent screen and possibly a second
	// factor, so the default is generous
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	// ================================================
	// three ways this ends: the browser came back, the caller gave up, or the
	// user never finished
	select {
	// ===============================
	// the code is exchanged here rather than in the handler so the browser
	// gets its page back without waiting on the token endpoint
	case o := <-s.result:
		if o.err != nil {
			return credstore.Token{}, o.err
		}
		return s.exchange(ctx, o.code, s.Desc.Redirect)

	// ===============================
	// the caller's cancellation wins over the timer
	case <-ctx.Done():
		return credstore.Token{}, ctx.Err()

	// ===============================
	// naming the limit tells the user this was a wait, not a rejection
	case <-timer.C:
		return credstore.Token{}, fmt.Errorf("timed out after %s waiting for the browser to complete sign-in", timeout)
	}
}

// =============================================================================
//  Session.Complete - finishes the flow from a code the user pasted back
// =============================================================================

// Complete finishes a paste-the-code flow.
func (s *Session) Complete(ctx context.Context, pasted string) (credstore.Token, error) {
	// ===============================
	// symmetry with Wait: whichever way the flow ends, the session is done
	defer s.Close()

	// ===============================
	// a value copied out of a browser usually arrives with whitespace around
	// it, and an empty paste is a user mistake rather than a provider fault
	code := strings.TrimSpace(pasted)
	if code == "" {
		return credstore.Token{}, errors.New("no code was provided")
	}

	// ================================================
	// the state check, in the form a pasted value allows
	// ===============================
	// Some providers hand back "code#state" as a single string.
	if s.Desc.SplitFragmentState {
		// ===============================
		// refusing a mismatched half is the same guarantee the callback
		// listener gives: this value belongs to this request or to none
		if c, st, ok := strings.Cut(code, "#"); ok {
			code = c
			if st != s.state {
				return credstore.Token{}, errors.New("the pasted value did not match this sign-in request; start again")
			}
		}
	}

	// ===============================
	// the exchange has to name the redirect the authorization request named,
	// which for a manual flow is the vendor's display page
	redirect := s.Desc.ManualRedirect
	if redirect == "" {
		redirect = s.Desc.Redirect
	}
	return s.exchange(ctx, code, redirect)
}

// =============================================================================
//  Session.Close - gives the vendor's fixed callback port back
// =============================================================================

// Close releases the callback listener. Safe to call more than once, and safe
// to call concurrently with the listener still serving.
func (s *Session) Close() {
	s.closeOnce.Do(func() {
		// ===============================
		// a graceful shutdown lets the browser finish reading the page it was
		// just served, so the user does not see a broken tab
		if s.srv != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = s.srv.Shutdown(ctx)
		}

		// ===============================
		// the port must be free before the next sign-in tries to bind it, and
		// nothing else may pick it
		if s.listener != nil {
			_ = s.listener.Close()
		}
	})

	// ===============================
	// Unblock any waiter that is still parked on the result channel.
	s.finish(outcome{err: errors.New("sign-in was cancelled")})
}
