package authapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/idrak/subc/internal/core"
	"github.com/idrak/subc/internal/credstore"
	"github.com/idrak/subc/internal/oauth"
	"github.com/idrak/subc/internal/provider"
)

// fakeProvider implements just enough of the provider contract to exercise the
// sign-in routes without touching a real vendor.
type fakeProvider struct {
	tokenURL string
	port     string

	mu    sync.Mutex
	token credstore.Token
}

func (f *fakeProvider) Name() string                                 { return "fake" }
func (f *fakeProvider) Health(context.Context) error                 { return nil }
func (f *fakeProvider) Models(context.Context) ([]core.Model, error) { return nil, nil }
func (f *fakeProvider) Chat(context.Context, *core.Request) (core.Stream, error) {
	return nil, core.Errorf(501, "not_implemented", "not used in this test")
}

func (f *fakeProvider) AuthDescriptor() *oauth.Descriptor {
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

func (f *fakeProvider) SaveToken(t credstore.Token) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.token = t
	return nil
}

func (f *fakeProvider) Forget() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.token = credstore.Token{}
	return nil
}

func (f *fakeProvider) CredentialSource() string { return "test store" }

func (f *fakeProvider) PeekCredential() (credstore.Token, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.token.AccessToken == "" {
		return credstore.Token{}, credstore.ErrNotFound
	}
	return f.token, nil
}

func newFixture(t *testing.T, port string) (*httptest.Server, *fakeProvider) {
	t.Helper()

	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"access_token":"at_fake","refresh_token":"rt","expires_in":3600}`))
	}))
	t.Cleanup(tokenSrv.Close)

	fp := &fakeProvider{tokenURL: tokenSrv.URL, port: port}
	reg := provider.NewRegistry()
	reg.Register(fp)

	mux := http.NewServeMux()
	(&Handler{Registry: reg}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, fp
}

func getJSON(t *testing.T, srv *httptest.Server, path string, out any) int {
	t.Helper()
	resp, err := srv.Client().Get(srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		_ = json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode
}

func postJSON(t *testing.T, srv *httptest.Server, path, body string, out any) int {
	t.Helper()
	resp, err := srv.Client().Post(srv.URL+path, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		_ = json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode
}

func TestStatusReportsSignedOutThenSignedIn(t *testing.T) {
	srv, fp := newFixture(t, "45881")

	var st struct {
		Providers []provider.AuthStatus `json:"providers"`
	}
	if code := getJSON(t, srv, "/auth/status", &st); code != http.StatusOK {
		t.Fatalf("status code = %d", code)
	}
	if len(st.Providers) != 1 || st.Providers[0].SignedIn {
		t.Fatalf("providers = %+v", st.Providers)
	}
	if !st.Providers[0].CanSignIn || st.Providers[0].DisplayName != "Fake Provider" {
		t.Errorf("descriptor was not reflected in status: %+v", st.Providers[0])
	}

	_ = fp.SaveToken(credstore.Token{AccessToken: "at", Plan: "pro"})

	st.Providers = nil
	getJSON(t, srv, "/auth/status", &st)
	if !st.Providers[0].SignedIn || st.Providers[0].Plan != "pro" {
		t.Fatalf("after sign-in: %+v", st.Providers[0])
	}
}

func TestSignInFlowStoresCredential(t *testing.T) {
	srv, fp := newFixture(t, "45882")

	var started struct {
		AuthURL string `json:"auth_url"`
		Hint    string `json:"hint"`
	}
	if code := postJSON(t, srv, "/auth/fake/start", `{}`, &started); code != http.StatusOK {
		t.Fatalf("start code = %d", code)
	}
	if started.Hint != "sign in please" {
		t.Errorf("hint = %q", started.Hint)
	}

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

	resp, err := http.Get("http://127.0.0.1:45882/auth/callback?code=abc&state=" + url.QueryEscape(state))
	if err != nil {
		t.Fatalf("callback: %v", err)
	}
	resp.Body.Close()

	if code := <-waitDone; code != http.StatusOK {
		t.Fatalf("wait code = %d", code)
	}

	tok, err := fp.PeekCredential()
	if err != nil {
		t.Fatalf("credential was not saved: %v", err)
	}
	if tok.AccessToken != "at_fake" {
		t.Errorf("saved token = %+v", tok)
	}
}

// Starting again must replace the earlier attempt rather than failing on the
// port the abandoned session still holds.
func TestRestartingSignInReleasesThePort(t *testing.T) {
	srv, _ := newFixture(t, "45883")

	if code := postJSON(t, srv, "/auth/fake/start", `{}`, nil); code != http.StatusOK {
		t.Fatalf("first start = %d", code)
	}
	var second struct {
		AuthURL string `json:"auth_url"`
		Error   string `json:"error"`
	}
	if code := postJSON(t, srv, "/auth/fake/start", `{}`, &second); code != http.StatusOK {
		t.Fatalf("second start = %d (%s)", code, second.Error)
	}
	if second.AuthURL == "" {
		t.Error("second start returned no authorization URL")
	}
}

func TestLogoutClearsCredential(t *testing.T) {
	srv, fp := newFixture(t, "45884")
	_ = fp.SaveToken(credstore.Token{AccessToken: "at"})

	if code := postJSON(t, srv, "/auth/fake/logout", `{}`, nil); code != http.StatusOK {
		t.Fatalf("logout code = %d", code)
	}
	if _, err := fp.PeekCredential(); err == nil {
		t.Error("credential survived logout")
	}
}

func TestUnknownProviderIs404(t *testing.T) {
	srv, _ := newFixture(t, "45885")
	if code := postJSON(t, srv, "/auth/nope/start", `{}`, nil); code != http.StatusNotFound {
		t.Fatalf("code = %d, want 404", code)
	}
}

func TestCompleteWithoutStartIs404(t *testing.T) {
	srv, _ := newFixture(t, "45886")
	if code := postJSON(t, srv, "/auth/fake/complete", `{"code":"x"}`, nil); code != http.StatusNotFound {
		t.Fatalf("code = %d, want 404", code)
	}
}

func TestPageRenders(t *testing.T) {
	srv, _ := newFixture(t, "45887")
	resp, err := srv.Client().Get(srv.URL + "/auth")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("code = %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("content-type = %q", ct)
	}
	body := make([]byte, 8192)
	n, _ := resp.Body.Read(body)
	if !strings.Contains(string(body[:n]), "Fake Provider") {
		t.Error("page did not list the provider")
	}
}
