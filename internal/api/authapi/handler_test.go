// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/authapi/handler_test.go
// Purpose       : Route-level tests of the sign-in routes with a fake vendor
// =============================================================================

package authapi

import (
	// ===============================
	// standard library
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/core"
	"github.com/idrak/subc/internal/credstore"
	"github.com/idrak/subc/internal/oauth"
	"github.com/idrak/subc/internal/provider"
)

// =============================================================================
//  fakeProvider - a vendor stand-in the sign-in routes can be driven against
// =============================================================================

// fakeProvider implements just enough of the provider contract to exercise the
// sign-in routes without touching a real vendor.
type fakeProvider struct {
	// ================================================
	// the local test server that answers the token exchange
	tokenURL string

	// ================================================
	// each test gets its own port, so two tests never fight over one socket
	port string

	// ================================================
	// the callback goroutine writes the token while the test reads it
	mu sync.Mutex

	// ================================================
	// stands in for the credential store: what a sign-in saved
	token credstore.Token
}

// =============================================================================
//  Name - the registry key the routes address this provider by
// =============================================================================

func (f *fakeProvider) Name() string { return "fake" }

// =============================================================================
//  Health - always well, since no vendor is actually reached
// =============================================================================

func (f *fakeProvider) Health(context.Context) error { return nil }

// =============================================================================
//  Models - no catalogue, because these tests only exercise sign-in
// =============================================================================

func (f *fakeProvider) Models(context.Context) ([]core.Model, error) { return nil, nil }

// =============================================================================
//  Chat - refuses, so a test that strays into inference fails loudly
// =============================================================================

func (f *fakeProvider) Chat(context.Context, *core.Request) (core.Stream, error) {
	return nil, core.Errorf(501, "not_implemented", "not used in this test")
}

// =============================================================================
//  AuthDescriptor - the flow the handler is asked to run
// =============================================================================

func (f *fakeProvider) AuthDescriptor() *oauth.Descriptor {
	// ===============================
	// the authorize URL is never fetched, but the token URL is, so only that
	// one points at a live test server; the redirect names the fixed port a
	// real vendor would have registered
	return &oauth.Descriptor{
		Provider:     "fake",
		DisplayName:  "Fake Provider",
		ClientID:     "cid",
		AuthorizeURL: "https://example.invalid/authorize",
		TokenURL:     f.tokenURL,
		Redirect:     "http://localhost:" + f.port + "/auth/callback",
		Scopes:       []string{"openid"},
		Hint:         "sign in please",
	}
}

// =============================================================================
//  SaveToken - stands in for writing the credential to disk
// =============================================================================

func (f *fakeProvider) SaveToken(t credstore.Token) error {
	// ===============================
	// the handler saves from a background goroutine, so the write is locked
	f.mu.Lock()
	defer f.mu.Unlock()
	f.token = t
	return nil
}

// =============================================================================
//  Forget - stands in for deleting the stored credential
// =============================================================================

func (f *fakeProvider) Forget() error {
	// ===============================
	// the zero token is how this store spells "nothing saved"
	f.mu.Lock()
	defer f.mu.Unlock()
	f.token = credstore.Token{}
	return nil
}

// =============================================================================
//  CredentialSource - what the status line says a credential came from
// =============================================================================

func (f *fakeProvider) CredentialSource() string { return "test store" }

// =============================================================================
//  PeekCredential - reads back what a sign-in saved, without using it
// =============================================================================

func (f *fakeProvider) PeekCredential() (credstore.Token, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	// ===============================
	// an empty access token means no sign-in has landed, which the caller
	// must see as absence rather than as an empty credential
	if f.token.AccessToken == "" {
		return credstore.Token{}, credstore.ErrNotFound
	}

	// ===============================
	// return the value
	return f.token, nil
}

// =============================================================================
//  newFixture - a server carrying the sign-in routes and one fake provider
// =============================================================================

func newFixture(t *testing.T, port string) (*httptest.Server, *fakeProvider) {
	t.Helper()

	// ===============================
	// the vendor's token endpoint, answering the exchange with a fixed token
	// the assertions can recognise
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"access_token":"at_fake","refresh_token":"rt","expires_in":3600}`))
	}))
	t.Cleanup(tokenSrv.Close)

	// ===============================
	// a registry holding exactly one provider, so status has a known shape
	fp := &fakeProvider{tokenURL: tokenSrv.URL, port: port}
	reg := provider.NewRegistry()
	reg.Register(fp)

	// ===============================
	// the routes are exercised through a real mux and a real server, because
	// the path patterns are part of what is under test
	mux := http.NewServeMux()
	(&Handler{Registry: reg}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	// ===============================
	// the provider comes back too, so a test can inspect what was saved
	return srv, fp
}

// =============================================================================
//  getJSON - a GET whose body is decoded into out, returning the status
// =============================================================================

func getJSON(t *testing.T, srv *httptest.Server, path string, out any) int {
	t.Helper()

	// ===============================
	// a transport failure is a broken test rather than a failed assertion
	resp, err := srv.Client().Get(srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	// ===============================
	// several callers only care about the status, and an error body will not
	// fit their out shape anyway
	if out != nil {
		_ = json.NewDecoder(resp.Body).Decode(out)
	}

	// ===============================
	// return the value
	return resp.StatusCode
}

// =============================================================================
//  postJSON - a POST whose body is decoded into out, returning the status
// =============================================================================

func postJSON(t *testing.T, srv *httptest.Server, path, body string, out any) int {
	t.Helper()

	// ===============================
	// a transport failure is a broken test rather than a failed assertion
	resp, err := srv.Client().Post(srv.URL+path, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	// ===============================
	// decoding is optional for the same reason as in getJSON
	if out != nil {
		_ = json.NewDecoder(resp.Body).Decode(out)
	}

	// ===============================
	// return the value
	return resp.StatusCode
}

// =============================================================================
//  TestStatusReportsSignedOutThenSignedIn - status tracks the stored token
// =============================================================================

func TestStatusReportsSignedOutThenSignedIn(t *testing.T) {
	srv, fp := newFixture(t, "45881")

	// ================================================
	// before any sign-in: known, offered, and not yet connected
	// ================================================

	// ===============================
	// the shape the page and the CLI both read
	var st struct {
		Providers []provider.AuthStatus `json:"providers"`
	}
	if code := getJSON(t, srv, "/auth/status", &st); code != http.StatusOK {
		t.Fatalf("status code = %d", code)
	}

	// ===============================
	// exactly the one registered provider, reported as signed out
	if len(st.Providers) != 1 || st.Providers[0].SignedIn {
		t.Fatalf("providers = %+v", st.Providers)
	}

	// ===============================
	// the descriptor is what makes the row offer a Connect button and show
	// the vendor's own name
	if !st.Providers[0].CanSignIn || st.Providers[0].DisplayName != "Fake Provider" {
		t.Errorf("descriptor was not reflected in status: %+v", st.Providers[0])
	}

	// ================================================
	// with a credential in the store, status must change with it
	// ================================================

	// ===============================
	// saving directly stands in for a completed sign-in
	_ = fp.SaveToken(credstore.Token{AccessToken: "at", Plan: "pro"})

	// ===============================
	// cleared so a stale slice cannot pass the assertion below
	st.Providers = nil
	getJSON(t, srv, "/auth/status", &st)

	// ===============================
	// the plan is what tells the user which models the account reaches, so
	// it has to survive the round trip
	if !st.Providers[0].SignedIn || st.Providers[0].Plan != "pro" {
		t.Fatalf("after sign-in: %+v", st.Providers[0])
	}
}

// =============================================================================
//  TestSignInFlowStoresCredential - the loopback flow end to end
// =============================================================================

func TestSignInFlowStoresCredential(t *testing.T) {
	srv, fp := newFixture(t, "45882")

	// ===============================
	// starting the flow hands back where to send the user and what to tell
	// them when they get there
	var started struct {
		AuthURL string `json:"auth_url"`
		Hint    string `json:"hint"`
	}
	if code := postJSON(t, srv, "/auth/fake/start", `{}`, &started); code != http.StatusOK {
		t.Fatalf("start code = %d", code)
	}

	// ===============================
	// the vendor's hint reaches the caller unchanged, since the page shows it
	if started.Hint != "sign in please" {
		t.Errorf("hint = %q", started.Hint)
	}

	// ===============================
	// the state is the only thing tying the callback to this attempt, so the
	// test has to send back the one the server minted
	u, err := url.Parse(started.AuthURL)
	if err != nil {
		t.Fatal(err)
	}
	state := u.Query().Get("state")
	if state == "" {
		t.Fatal("no state in the authorization URL")
	}

	// Drive the callback the way the provider's redirect would.
	waitDone := make(chan int, 1)
	go func() {
		var out map[string]any
		waitDone <- getJSON(t, srv, "/auth/fake/wait", &out)
	}()

	// ===============================
	// this hits the fixed loopback port the descriptor registered, which the
	// started session is holding open
	resp, err := http.Get("http://127.0.0.1:45882/auth/callback?code=abc&state=" + url.QueryEscape(state))
	if err != nil {
		t.Fatalf("callback: %v", err)
	}
	resp.Body.Close()

	// ===============================
	// the waiter unblocking is the server's own report that the flow resolved
	if code := <-waitDone; code != http.StatusOK {
		t.Fatalf("wait code = %d", code)
	}

	// ===============================
	// the point of the whole flow: the credential is in the store afterwards
	tok, err := fp.PeekCredential()
	if err != nil {
		t.Fatalf("credential was not saved: %v", err)
	}

	// ===============================
	// the token the fake vendor issued, proving the exchange really ran
	if tok.AccessToken != "at_fake" {
		t.Errorf("saved token = %+v", tok)
	}
}

// =============================================================================
//  TestRestartingSignInReleasesThePort - a second start is never blocked
// =============================================================================

// Starting again must replace the earlier attempt rather than failing on the
// port the abandoned session still holds.
func TestRestartingSignInReleasesThePort(t *testing.T) {
	srv, _ := newFixture(t, "45883")

	// ===============================
	// the first attempt takes the provider's fixed callback port
	if code := postJSON(t, srv, "/auth/fake/start", `{}`, nil); code != http.StatusOK {
		t.Fatalf("first start = %d", code)
	}

	// ===============================
	// this stands for the user who closed the tab and pressed Connect again
	var second struct {
		AuthURL string `json:"auth_url"`
		Error   string `json:"error"`
	}
	if code := postJSON(t, srv, "/auth/fake/start", `{}`, &second); code != http.StatusOK {
		t.Fatalf("second start = %d (%s)", code, second.Error)
	}

	// ===============================
	// a URL means the port was really released and re-bound, not that the
	// old attempt was quietly reused
	if second.AuthURL == "" {
		t.Error("second start returned no authorization URL")
	}
}

// =============================================================================
//  TestLogoutClearsCredential - signing out really empties the store
// =============================================================================

func TestLogoutClearsCredential(t *testing.T) {
	srv, fp := newFixture(t, "45884")

	// ===============================
	// something has to be stored before removing it means anything
	_ = fp.SaveToken(credstore.Token{AccessToken: "at"})

	// ===============================
	// the route reports success
	if code := postJSON(t, srv, "/auth/fake/logout", `{}`, nil); code != http.StatusOK {
		t.Fatalf("logout code = %d", code)
	}

	// ===============================
	// and the store agrees, which is what the user is promised
	if _, err := fp.PeekCredential(); err == nil {
		t.Error("credential survived logout")
	}
}

// =============================================================================
//  TestUnknownProviderIs404 - a name nobody registered is refused
// =============================================================================

func TestUnknownProviderIs404(t *testing.T) {
	srv, _ := newFixture(t, "45885")

	// ===============================
	// a typo must not open a flow, and 404 is what tells the caller the name
	// itself is wrong
	if code := postJSON(t, srv, "/auth/nope/start", `{}`, nil); code != http.StatusNotFound {
		t.Fatalf("code = %d, want 404", code)
	}
}

// =============================================================================
//  TestCompleteWithoutStartIs404 - a pasted code needs an attempt to belong to
// =============================================================================

func TestCompleteWithoutStartIs404(t *testing.T) {
	srv, _ := newFixture(t, "45886")

	// ===============================
	// without a started session there is no verifier to exchange the code
	// with, so the route refuses instead of guessing
	if code := postJSON(t, srv, "/auth/fake/complete", `{"code":"x"}`, nil); code != http.StatusNotFound {
		t.Fatalf("code = %d, want 404", code)
	}
}

// =============================================================================
//  TestPageRenders - the browser-only route serves a usable page
// =============================================================================

func TestPageRenders(t *testing.T) {
	srv, _ := newFixture(t, "45887")

	// ===============================
	// this route is the whole reason the package exists, so it is fetched
	// exactly as a browser would
	resp, err := srv.Client().Get(srv.URL + "/auth")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("code = %d", resp.StatusCode)
	}

	// ===============================
	// without an HTML content type the browser would show the markup rather
	// than render it
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("content-type = %q", ct)
	}

	// ===============================
	// only the head of the body is read: the provider rows come early, and
	// the page is mostly inline styling after that
	body := make([]byte, 8192)
	n, _ := resp.Body.Read(body)
	if !strings.Contains(string(body[:n]), "Fake Provider") {
		t.Error("page did not list the provider")
	}
}
