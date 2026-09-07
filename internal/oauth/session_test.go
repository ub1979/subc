// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/oauth/session_test.go
// Purpose       : Tests one sign-in session from authorization URL to token
// =============================================================================

package oauth

import (
	// ===============================
	// standard library
	"context"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/credstore"
)

// =============================================================================
//  tokenServer - a stand-in provider that records what the exchange sent
// =============================================================================

// tokenServer stands in for the provider's token endpoint and records what the
// exchange sent, so the test can verify PKCE rather than just the happy path.
func tokenServer(t *testing.T, onExchange func(map[string]string)) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// ================================================
		// the exchange may arrive in either encoding, and the assertions care
		// about the fields rather than the wire format
		fields := map[string]string{}
		if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			// ===============================
			// a body this server cannot read means the exchange sent
			// something unexpected, which is a test failure and not a skip
			var body map[string]string
			if err := decodeJSON(r, &body); err != nil {
				t.Errorf("decoding exchange body: %v", err)
			}
			fields = body
		} else {
			// ===============================
			// the form branch, flattened to the same shape so the callers
			// assert on one thing
			if err := r.ParseForm(); err != nil {
				t.Errorf("parsing exchange form: %v", err)
			}
			for k := range r.PostForm {
				fields[k] = r.PostForm.Get(k)
			}
		}

		// ===============================
		// handing the fields to the test is the point of this server; a test
		// that only needs a token passes nil
		if onExchange != nil {
			onExchange(fields)
		}

		// ===============================
		// the conventional token shape, so ParseStandardToken is exercised
		// along with everything else
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"access_token":"at_1","refresh_token":"rt_1","expires_in":3600,"scope":"a b"}`))
	}))
}

// =============================================================================
//  testDescriptor - a provider whose only real endpoint is the test server's
// =============================================================================

func testDescriptor(tokenURL string, port string) *Descriptor {
	// ===============================
	// the authorize URL is never fetched, so it can be unroutable; the token
	// URL has to be the live test server, and the port has to be one no other
	// test in this file is holding
	return &Descriptor{
		Provider:     "test",
		DisplayName:  "Test Provider",
		ClientID:     "client_123",
		AuthorizeURL: "https://example.invalid/oauth/authorize",
		TokenURL:     tokenURL,
		Redirect:     "http://localhost:" + port + "/auth/callback",
		Scopes:       []string{"openid", "profile"},
		ExtraAuth:    map[string]string{"custom": "yes"},
	}
}

// =============================================================================
//  TestAuthURLCarriesPKCEAndState - the URL must carry the challenge, never
//  the verifier
// =============================================================================

func TestAuthURLCarriesPKCEAndState(t *testing.T) {
	// ===============================
	// no exchange happens in this test, but Start still needs a token URL it
	// can put in the descriptor
	ts := tokenServer(t, nil)
	defer ts.Close()

	// ===============================
	// a real listener is bound, so the session has to be closed or the port
	// stays held for the rest of the run
	s, err := Start(testDescriptor(ts.URL, "45991"), false)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer s.Close()

	// ===============================
	// the URL is what the user's browser will parse, so the test parses it
	// the same way rather than matching substrings
	u, err := url.Parse(s.AuthURL)
	if err != nil {
		t.Fatalf("auth URL is not a URL: %v", err)
	}
	q := u.Query()

	// ================================================
	// the request the provider has to be able to answer
	// ===============================
	// without these two the provider cannot tell which flow or which client
	// is asking
	if q.Get("response_type") != "code" || q.Get("client_id") != "client_123" {
		t.Errorf("query = %v", q)
	}

	// ===============================
	// plain would send the verifier itself, which is what S256 exists to
	// avoid
	if q.Get("code_challenge_method") != "S256" {
		t.Errorf("challenge method = %q", q.Get("code_challenge_method"))
	}

	// ===============================
	// scopes go on the wire space-joined, not as a repeated parameter
	if q.Get("scope") != "openid profile" {
		t.Errorf("scope = %q", q.Get("scope"))
	}

	// ===============================
	// a provider that needs its own parameter cannot sign in without it
	if q.Get("custom") != "yes" {
		t.Error("extra authorization parameters were dropped")
	}

	// ===============================
	// with no state there is nothing for the callback to be checked against
	if q.Get("state") == "" {
		t.Error("no state parameter")
	}

	// ================================================
	// the security properties this whole flow rests on
	// ===============================
	// The verifier must never appear in the URL — that would defeat PKCE.
	if strings.Contains(s.AuthURL, s.pkce.Verifier) {
		t.Fatal("the PKCE verifier leaked into the authorization URL")
	}

	// ===============================
	// The challenge must actually be S256 of the verifier.
	sum := sha256.Sum256([]byte(s.pkce.Verifier))
	if want := base64.RawURLEncoding.EncodeToString(sum[:]); q.Get("code_challenge") != want {
		t.Errorf("challenge does not match the verifier")
	}
}

// =============================================================================
//  TestCallbackCompletesAndExchangesVerifier - the happy path, end to end
// =============================================================================

func TestCallbackCompletesAndExchangesVerifier(t *testing.T) {
	// ===============================
	// capturing the exchange fields is how the test proves the verifier was
	// presented, rather than only that a token came back
	var sent map[string]string
	ts := tokenServer(t, func(f map[string]string) { sent = f })
	defer ts.Close()

	desc := testDescriptor(ts.URL, "45992")
	s, err := Start(desc, false)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	// ===============================
	// the session's own state is echoed back, because a mismatch is what the
	// next test covers and would fail this one for the wrong reason
	state := url.Values{}
	state.Set("code", "auth_code_abc")
	state.Set("state", s.state)
	callback := "http://127.0.0.1:45992/auth/callback?" + state.Encode()

	// ===============================
	// Wait blocks, so it has to be parked before the callback is made or the
	// handler would have nobody to hand the code to
	done := make(chan struct {
		tok credstore.Token
		err error
	}, 1)
	go func() {
		tok, err := s.Wait(context.Background(), 5*time.Second)
		done <- struct {
			tok credstore.Token
			err error
		}{tok, err}
	}()

	// ===============================
	// standing in for the browser the provider would have redirected
	resp, err := http.Get(callback)
	if err != nil {
		t.Fatalf("calling the callback: %v", err)
	}
	resp.Body.Close()

	// ===============================
	// the browser gets its page back before the exchange runs, so a non-200
	// here means the callback itself was rejected
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("callback status = %d", resp.StatusCode)
	}

	// ================================================
	// what the caller of Wait ends up holding
	got := <-done
	if got.err != nil {
		t.Fatalf("Wait: %v", got.err)
	}

	// ===============================
	// both halves are stored: without the refresh token the credential dies
	// at the first expiry
	if got.tok.AccessToken != "at_1" || got.tok.RefreshToken != "rt_1" {
		t.Fatalf("token = %+v", got.tok)
	}

	// ===============================
	// a zero expiry would be read as a token that never needs refreshing
	if got.tok.Expires.IsZero() {
		t.Error("expiry was not derived from expires_in")
	}

	// ================================================
	// what the provider actually received
	// ===============================
	// the code from the callback has to be the one exchanged, not a stale one
	if sent["code"] != "auth_code_abc" {
		t.Errorf("exchange code = %q", sent["code"])
	}

	// ===============================
	// this is the moment the verifier is meant to leave the process; without
	// it the provider cannot match the challenge and PKCE buys nothing
	if sent["code_verifier"] != s.pkce.Verifier {
		t.Error("exchange did not send the PKCE verifier")
	}

	// ===============================
	// providers compare the exchange's redirect against the authorization
	// request's, so the two have to be the same string
	if sent["redirect_uri"] != desc.Redirect {
		t.Errorf("exchange redirect_uri = %q", sent["redirect_uri"])
	}
}

// =============================================================================
//  TestCallbackRejectsBadState - a callback we did not start is refused
// =============================================================================

// A callback whose state does not match must be refused: it is either a stale
// tab or a cross-site attempt, and either way it is not our flow.
func TestCallbackRejectsBadState(t *testing.T) {
	// ===============================
	// reaching the token endpoint at all would already be the failure, so the
	// stand-in provider fails the test if it is called
	ts := tokenServer(t, func(map[string]string) {
		t.Error("token exchange must not run for a mismatched state")
	})
	defer ts.Close()

	s, err := Start(testDescriptor(ts.URL, "45993"), false)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	// ===============================
	// the waiter has to be parked to see the rejection the handler records
	done := make(chan error, 1)
	go func() {
		_, err := s.Wait(context.Background(), 5*time.Second)
		done <- err
	}()

	// ===============================
	// a well-formed callback in every respect except the one that matters
	resp, err := http.Get("http://127.0.0.1:45993/auth/callback?code=x&state=wrong")
	if err != nil {
		t.Fatalf("calling the callback: %v", err)
	}
	resp.Body.Close()

	// ===============================
	// the browser is told plainly that nothing was accepted
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("callback status = %d, want 400", resp.StatusCode)
	}

	// ===============================
	// the waiter must fail for the state reason specifically, not time out
	// and look like a slow user
	if err := <-done; err == nil || !strings.Contains(err.Error(), "state") {
		t.Fatalf("err = %v, want a state mismatch", err)
	}
}

// =============================================================================
//  TestCallbackSurfacesProviderError - the provider's own reason reaches the
//  user
// =============================================================================

// A provider that refuses (user cancelled, say) must surface its reason rather
// than a generic timeout.
func TestCallbackSurfacesProviderError(t *testing.T) {
	ts := tokenServer(t, nil)
	defer ts.Close()

	s, err := Start(testDescriptor(ts.URL, "45994"), false)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := s.Wait(context.Background(), 5*time.Second)
		done <- err
	}()

	// ===============================
	// the shape a provider uses when the user declines at the consent screen
	resp, _ := http.Get("http://127.0.0.1:45994/auth/callback?error=access_denied&error_description=user+said+no")
	if resp != nil {
		resp.Body.Close()
	}

	// ===============================
	// the description has to survive into the error, because "timed out" would
	// send the user looking for a network fault that is not there
	err = <-done
	if err == nil || !strings.Contains(err.Error(), "user said no") {
		t.Fatalf("err = %v", err)
	}
}

// =============================================================================
//  TestStartReportsPortInUse - a busy callback port fails loudly at Start
// =============================================================================

// Two sign-ins cannot share the provider's fixed callback port, and the error
// has to say so plainly rather than hanging.
func TestStartReportsPortInUse(t *testing.T) {
	ts := tokenServer(t, nil)
	defer ts.Close()

	// ===============================
	// the first session holds the port for as long as it is open, which is
	// exactly the situation a vendor CLI mid-login creates
	first, err := Start(testDescriptor(ts.URL, "45995"), false)
	if err != nil {
		t.Fatalf("first Start: %v", err)
	}
	defer first.Close()

	// ===============================
	// failing at Start is what keeps the user from being sent to a browser
	// whose redirect would land on the other process
	if _, err := Start(testDescriptor(ts.URL, "45995"), false); err == nil {
		t.Fatal("expected the second Start to fail on the busy port")
	} else if !strings.Contains(err.Error(), "45995") {
		// ===============================
		// naming the port is what makes the message actionable
		t.Errorf("error does not name the port: %v", err)
	}
}

// =============================================================================
//  TestManualCompleteSplitsFragmentState - the pasted "code#state" form
// =============================================================================

// The paste-the-code flow must split "code#state" and verify the state half.
func TestManualCompleteSplitsFragmentState(t *testing.T) {
	var sent map[string]string
	ts := tokenServer(t, func(f map[string]string) { sent = f })
	defer ts.Close()

	// ===============================
	// a manual flow needs somewhere for the provider to display the code, and
	// this provider joins code and state into one string
	desc := testDescriptor(ts.URL, "45996")
	desc.ManualRedirect = "https://example.invalid/oauth/code/callback"
	desc.SplitFragmentState = true

	s, err := Start(desc, true)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	// ===============================
	// sending the loopback redirect here would take the user to a port
	// nothing is listening on, since a manual session binds no listener
	if !strings.Contains(s.AuthURL, url.QueryEscape(desc.ManualRedirect)) {
		t.Error("manual flow did not use the manual redirect URI")
	}

	// ===============================
	// the paste carries both halves, exactly as the provider's page shows it
	tok, err := s.Complete(context.Background(), "code_xyz#"+s.state)
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if tok.AccessToken != "at_1" {
		t.Errorf("token = %+v", tok)
	}

	// ===============================
	// the state half is a check, not part of the credential; sending it as
	// the code would have the provider reject the exchange
	if sent["code"] != "code_xyz" {
		t.Errorf("exchange code = %q, want the part before the fragment", sent["code"])
	}
}

// =============================================================================
//  TestManualCompleteRejectsWrongState - pasting someone else's value fails
// =============================================================================

func TestManualCompleteRejectsWrongState(t *testing.T) {
	// ===============================
	// the state is checked before anything is sent, so the stand-in provider
	// must never be reached
	ts := tokenServer(t, func(map[string]string) {
		t.Error("token exchange must not run for a mismatched state")
	})
	defer ts.Close()

	desc := testDescriptor(ts.URL, "45997")
	desc.ManualRedirect = "https://example.invalid/oauth/code/callback"
	desc.SplitFragmentState = true

	s, err := Start(desc, true)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	// ===============================
	// pasting a value from a different sign-in is the manual flow's version of
	// the mismatched callback, and it has to be refused the same way
	if _, err := s.Complete(context.Background(), "code_xyz#not-the-state"); err == nil {
		t.Fatal("expected the mismatched state to be rejected")
	}
}
