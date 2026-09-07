package oauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/idrak/subc/internal/credstore"
)

// tokenServer stands in for the provider's token endpoint and records what the
// exchange sent, so the test can verify PKCE rather than just the happy path.
func tokenServer(t *testing.T, onExchange func(map[string]string)) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fields := map[string]string{}
		if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			var body map[string]string
			if err := decodeJSON(r, &body); err != nil {
				t.Errorf("decoding exchange body: %v", err)
			}
			fields = body
		} else {
			if err := r.ParseForm(); err != nil {
				t.Errorf("parsing exchange form: %v", err)
			}
			for k := range r.PostForm {
				fields[k] = r.PostForm.Get(k)
			}
		}
		if onExchange != nil {
			onExchange(fields)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"access_token":"at_1","refresh_token":"rt_1","expires_in":3600,"scope":"a b"}`))
	}))
}

func testDescriptor(tokenURL string, port string) *Descriptor {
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

func TestAuthURLCarriesPKCEAndState(t *testing.T) {
	ts := tokenServer(t, nil)
	defer ts.Close()

	s, err := Start(testDescriptor(ts.URL, "45991"), false)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer s.Close()

	u, err := url.Parse(s.AuthURL)
	if err != nil {
		t.Fatalf("auth URL is not a URL: %v", err)
	}
	q := u.Query()

	if q.Get("response_type") != "code" || q.Get("client_id") != "client_123" {
		t.Errorf("query = %v", q)
	}
	if q.Get("code_challenge_method") != "S256" {
		t.Errorf("challenge method = %q", q.Get("code_challenge_method"))
	}
	if q.Get("scope") != "openid profile" {
		t.Errorf("scope = %q", q.Get("scope"))
	}
	if q.Get("custom") != "yes" {
		t.Error("extra authorization parameters were dropped")
	}
	if q.Get("state") == "" {
		t.Error("no state parameter")
	}
	// The verifier must never appear in the URL — that would defeat PKCE.
	if strings.Contains(s.AuthURL, s.pkce.Verifier) {
		t.Fatal("the PKCE verifier leaked into the authorization URL")
	}
	// The challenge must actually be S256 of the verifier.
	sum := sha256.Sum256([]byte(s.pkce.Verifier))
	if want := base64.RawURLEncoding.EncodeToString(sum[:]); q.Get("code_challenge") != want {
		t.Errorf("challenge does not match the verifier")
	}
}

func TestCallbackCompletesAndExchangesVerifier(t *testing.T) {
	var sent map[string]string
	ts := tokenServer(t, func(f map[string]string) { sent = f })
	defer ts.Close()

	desc := testDescriptor(ts.URL, "45992")
	s, err := Start(desc, false)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	state := url.Values{}
	state.Set("code", "auth_code_abc")
	state.Set("state", s.state)
	callback := "http://127.0.0.1:45992/auth/callback?" + state.Encode()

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

	resp, err := http.Get(callback)
	if err != nil {
		t.Fatalf("calling the callback: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("callback status = %d", resp.StatusCode)
	}

	got := <-done
	if got.err != nil {
		t.Fatalf("Wait: %v", got.err)
	}
	if got.tok.AccessToken != "at_1" || got.tok.RefreshToken != "rt_1" {
		t.Fatalf("token = %+v", got.tok)
	}
	if got.tok.Expires.IsZero() {
		t.Error("expiry was not derived from expires_in")
	}

	if sent["code"] != "auth_code_abc" {
		t.Errorf("exchange code = %q", sent["code"])
	}
	if sent["code_verifier"] != s.pkce.Verifier {
		t.Error("exchange did not send the PKCE verifier")
	}
	if sent["redirect_uri"] != desc.Redirect {
		t.Errorf("exchange redirect_uri = %q", sent["redirect_uri"])
	}
}

// A callback whose state does not match must be refused: it is either a stale
// tab or a cross-site attempt, and either way it is not our flow.
func TestCallbackRejectsBadState(t *testing.T) {
	ts := tokenServer(t, func(map[string]string) {
		t.Error("token exchange must not run for a mismatched state")
	})
	defer ts.Close()

	s, err := Start(testDescriptor(ts.URL, "45993"), false)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := s.Wait(context.Background(), 5*time.Second)
		done <- err
	}()

	resp, err := http.Get("http://127.0.0.1:45993/auth/callback?code=x&state=wrong")
	if err != nil {
		t.Fatalf("calling the callback: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("callback status = %d, want 400", resp.StatusCode)
	}
	if err := <-done; err == nil || !strings.Contains(err.Error(), "state") {
		t.Fatalf("err = %v, want a state mismatch", err)
	}
}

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

	resp, _ := http.Get("http://127.0.0.1:45994/auth/callback?error=access_denied&error_description=user+said+no")
	if resp != nil {
		resp.Body.Close()
	}
	err = <-done
	if err == nil || !strings.Contains(err.Error(), "user said no") {
		t.Fatalf("err = %v", err)
	}
}

// Two sign-ins cannot share the provider's fixed callback port, and the error
// has to say so plainly rather than hanging.
func TestStartReportsPortInUse(t *testing.T) {
	ts := tokenServer(t, nil)
	defer ts.Close()

	first, err := Start(testDescriptor(ts.URL, "45995"), false)
	if err != nil {
		t.Fatalf("first Start: %v", err)
	}
	defer first.Close()

	if _, err := Start(testDescriptor(ts.URL, "45995"), false); err == nil {
		t.Fatal("expected the second Start to fail on the busy port")
	} else if !strings.Contains(err.Error(), "45995") {
		t.Errorf("error does not name the port: %v", err)
	}
}

// The paste-the-code flow must split "code#state" and verify the state half.
func TestManualCompleteSplitsFragmentState(t *testing.T) {
	var sent map[string]string
	ts := tokenServer(t, func(f map[string]string) { sent = f })
	defer ts.Close()

	desc := testDescriptor(ts.URL, "45996")
	desc.ManualRedirect = "https://example.invalid/oauth/code/callback"
	desc.SplitFragmentState = true

	s, err := Start(desc, true)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if !strings.Contains(s.AuthURL, url.QueryEscape(desc.ManualRedirect)) {
		t.Error("manual flow did not use the manual redirect URI")
	}

	tok, err := s.Complete(context.Background(), "code_xyz#"+s.state)
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if tok.AccessToken != "at_1" {
		t.Errorf("token = %+v", tok)
	}
	if sent["code"] != "code_xyz" {
		t.Errorf("exchange code = %q, want the part before the fragment", sent["code"])
	}
}

func TestManualCompleteRejectsWrongState(t *testing.T) {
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
	if _, err := s.Complete(context.Background(), "code_xyz#not-the-state"); err == nil {
		t.Fatal("expected the mismatched state to be rejected")
	}
}
