package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/idrak/subc/internal/credstore"
)

// Descriptor describes one provider's sign-in flow. The client id and the
// redirect URI are the vendor's public client registration: the redirect must
// match what they registered exactly, which is why the callback port is fixed
// rather than chosen at random.
type Descriptor struct {
	Provider    string
	DisplayName string

	ClientID     string
	AuthorizeURL string
	TokenURL     string

	// Redirect is the redirect_uri sent in the authorization request and the
	// token exchange. Its host and port determine where we listen.
	Redirect string

	// ManualRedirect, when set, is used for the paste-the-code fallback, where
	// the provider displays the code instead of calling back.
	ManualRedirect string

	Scopes []string

	// ExtraAuth are additional query parameters on the authorization URL.
	ExtraAuth map[string]string

	// FormEncoded selects application/x-www-form-urlencoded for the token
	// exchange; the default is JSON.
	FormEncoded bool

	// ParseToken converts a successful token response into a Token. Providers
	// put the useful metadata in different places, so each supplies its own.
	ParseToken func([]byte) (credstore.Token, error)

	// SplitFragmentState handles providers whose pasted code arrives as
	// "code#state" rather than as separate fields.
	SplitFragmentState bool

	// Hint is shown to the user before the browser opens.
	Hint string
}

// callbackAddr derives the listen address from the redirect URI.
func (d *Descriptor) callbackAddr() (string, string, error) {
	u, err := url.Parse(d.Redirect)
	if err != nil {
		return "", "", fmt.Errorf("invalid redirect URI %q: %w", d.Redirect, err)
	}
	port := u.Port()
	if port == "" {
		return "", "", fmt.Errorf("redirect URI %q has no port; a loopback callback needs one", d.Redirect)
	}
	path := u.Path
	if path == "" {
		path = "/"
	}
	// Always bind loopback explicitly, whatever the URI says the host is.
	return "127.0.0.1:" + port, path, nil
}

// Session is one in-flight sign-in.
type Session struct {
	Desc *Descriptor

	// AuthURL is what the user must open.
	AuthURL string
	// Manual is true when there is no local callback and the user pastes the
	// code back instead.
	Manual bool
	// Started is when the flow began, for expiry.
	Started time.Time

	pkce  PKCE
	state string

	srv      *http.Server
	listener net.Listener

	once      sync.Once
	closeOnce sync.Once
	result    chan outcome
}

type outcome struct {
	code string
	err  error
}

// Start begins a sign-in. When manual is false it binds the provider's
// registered callback port, which fails fast if a vendor CLI is mid-login on
// the same port — better than a browser redirect that lands nowhere.
func Start(d *Descriptor, manual bool) (*Session, error) {
	if d.ClientID == "" || d.AuthorizeURL == "" || d.TokenURL == "" {
		return nil, fmt.Errorf("provider %q has an incomplete sign-in descriptor", d.Provider)
	}

	pkce, err := NewPKCE()
	if err != nil {
		return nil, err
	}
	state, err := NewState()
	if err != nil {
		return nil, err
	}

	s := &Session{
		Desc:    d,
		Manual:  manual,
		Started: time.Now(),
		pkce:    pkce,
		state:   state,
		result:  make(chan outcome, 1),
	}

	redirect := d.Redirect
	if manual {
		if d.ManualRedirect == "" {
			return nil, fmt.Errorf("%s does not support pasting the code back; a browser on this machine is required", d.DisplayName)
		}
		redirect = d.ManualRedirect
	} else {
		addr, path, err := d.callbackAddr()
		if err != nil {
			return nil, err
		}
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			return nil, fmt.Errorf("could not listen on %s for the sign-in callback: %w\n"+
				"This port is fixed by %s's registration. Close whatever is using it "+
				"(often a vendor CLI mid-login) and try again.", addr, err, d.DisplayName)
		}
		s.listener = ln
		s.serve(path)
	}

	s.AuthURL = s.buildAuthURL(redirect)
	return s, nil
}

func (s *Session) buildAuthURL(redirect string) string {
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", s.Desc.ClientID)
	q.Set("redirect_uri", redirect)
	q.Set("state", s.state)
	q.Set("code_challenge", s.pkce.Challenge)
	q.Set("code_challenge_method", s.pkce.Method)
	if len(s.Desc.Scopes) > 0 {
		q.Set("scope", strings.Join(s.Desc.Scopes, " "))
	}
	for k, v := range s.Desc.ExtraAuth {
		q.Set(k, v)
	}
	sep := "?"
	if strings.Contains(s.Desc.AuthorizeURL, "?") {
		sep = "&"
	}
	return s.Desc.AuthorizeURL + sep + q.Encode()
}

// serve runs the one-shot callback listener.
func (s *Session) serve(path string) {
	mux := http.NewServeMux()
	mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()

		if e := q.Get("error"); e != "" {
			desc := q.Get("error_description")
			if desc == "" {
				desc = e
			}
			s.finish(outcome{err: fmt.Errorf("%s refused the sign-in: %s", s.Desc.DisplayName, desc)})
			writePage(w, http.StatusBadRequest, "Sign-in refused", desc)
			return
		}

		// A mismatched state means this callback did not come from the request
		// we started. Refusing it is the entire point of the parameter.
		if got := q.Get("state"); got != s.state {
			s.finish(outcome{err: errors.New("sign-in callback carried an unexpected state value and was rejected")})
			writePage(w, http.StatusBadRequest, "Sign-in rejected",
				"The response did not match the request this server started. Nothing was saved. Please try again.")
			return
		}

		code := q.Get("code")
		if code == "" {
			s.finish(outcome{err: errors.New("sign-in callback carried no authorization code")})
			writePage(w, http.StatusBadRequest, "Sign-in incomplete", "No authorization code was returned.")
			return
		}

		s.finish(outcome{code: code})
		writePage(w, http.StatusOK, "Signed in",
			"You can close this tab and go back to subc.")
	})

	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	ln := s.listener
	s.srv = srv
	// Capture both locally: Close may run concurrently and clear the fields.
	go func() { _ = srv.Serve(ln) }()
}

func (s *Session) finish(o outcome) {
	s.once.Do(func() { s.result <- o })
}

// Wait blocks until the callback arrives, the context is cancelled, or the
// flow times out. It always releases the listener.
func (s *Session) Wait(ctx context.Context, timeout time.Duration) (credstore.Token, error) {
	defer s.Close()

	if s.Manual {
		return credstore.Token{}, errors.New("this session is a paste-the-code flow; call Complete with the code instead")
	}
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case o := <-s.result:
		if o.err != nil {
			return credstore.Token{}, o.err
		}
		return s.exchange(ctx, o.code, s.Desc.Redirect)
	case <-ctx.Done():
		return credstore.Token{}, ctx.Err()
	case <-timer.C:
		return credstore.Token{}, fmt.Errorf("timed out after %s waiting for the browser to complete sign-in", timeout)
	}
}

// Complete finishes a paste-the-code flow.
func (s *Session) Complete(ctx context.Context, pasted string) (credstore.Token, error) {
	defer s.Close()

	code := strings.TrimSpace(pasted)
	if code == "" {
		return credstore.Token{}, errors.New("no code was provided")
	}
	// Some providers hand back "code#state" as a single string.
	if s.Desc.SplitFragmentState {
		if c, st, ok := strings.Cut(code, "#"); ok {
			code = c
			if st != s.state {
				return credstore.Token{}, errors.New("the pasted value did not match this sign-in request; start again")
			}
		}
	}
	redirect := s.Desc.ManualRedirect
	if redirect == "" {
		redirect = s.Desc.Redirect
	}
	return s.exchange(ctx, code, redirect)
}

// Close releases the callback listener. Safe to call more than once, and safe
// to call concurrently with the listener still serving.
func (s *Session) Close() {
	s.closeOnce.Do(func() {
		if s.srv != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = s.srv.Shutdown(ctx)
		}
		if s.listener != nil {
			_ = s.listener.Close()
		}
	})
	// Unblock any waiter that is still parked on the result channel.
	s.finish(outcome{err: errors.New("sign-in was cancelled")})
}

// exchange trades the authorization code for tokens.
func (s *Session) exchange(ctx context.Context, code, redirect string) (credstore.Token, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	fields := map[string]string{
		"grant_type":    "authorization_code",
		"client_id":     s.Desc.ClientID,
		"code":          code,
		"redirect_uri":  redirect,
		"code_verifier": s.pkce.Verifier,
		"state":         s.state,
	}

	// These token endpoints are not all documented, and they do not agree on
	// the request encoding. Try the declared one, then the other if the server
	// rejects the format outright, rather than failing a sign-in over it.
	encodings := []bool{s.Desc.FormEncoded, !s.Desc.FormEncoded}

	var raw []byte
	var lastStatus int
	for i, form := range encodings {
		status, body, err := postToken(ctx, s.Desc.TokenURL, fields, form)
		if err != nil {
			return credstore.Token{}, fmt.Errorf("contacting %s: %w", s.Desc.TokenURL, err)
		}
		if status == http.StatusOK {
			raw = body
			break
		}
		lastStatus, raw = status, body
		// Only a format-level rejection is worth retrying; a rejected code or
		// verifier will fail identically in the other encoding.
		retryable := status == http.StatusUnsupportedMediaType || status == http.StatusBadRequest
		if i == len(encodings)-1 || !retryable {
			return credstore.Token{}, fmt.Errorf("token exchange with %s failed (%d): %s",
				s.Desc.DisplayName, status, condense(body))
		}
	}
	if raw == nil {
		return credstore.Token{}, fmt.Errorf("token exchange with %s failed (%d)", s.Desc.DisplayName, lastStatus)
	}

	parse := s.Desc.ParseToken
	if parse == nil {
		parse = ParseStandardToken
	}
	tok, err := parse(raw)
	if err != nil {
		return credstore.Token{}, err
	}
	if tok.AccessToken == "" {
		return credstore.Token{}, fmt.Errorf("%s returned no access token", s.Desc.DisplayName)
	}
	return tok, nil
}

// postToken performs one token-endpoint request in the given encoding and
// returns the status and body, leaving the interpretation to the caller.
func postToken(ctx context.Context, endpoint string, fields map[string]string, formEncoded bool) (int, []byte, error) {
	var (
		req *http.Request
		err error
	)
	if formEncoded {
		form := url.Values{}
		for k, v := range fields {
			form.Set(k, v)
		}
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
		if err == nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
	} else {
		body, merr := json.Marshal(fields)
		if merr != nil {
			return 0, nil, merr
		}
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(string(body)))
		if err == nil {
			req.Header.Set("Content-Type", "application/json")
		}
	}
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Accept", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, raw, nil
}

// ParseStandardToken reads a conventional OAuth token response.
func ParseStandardToken(raw []byte) (credstore.Token, error) {
	var out struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		IDToken      string `json:"id_token"`
		ExpiresIn    int    `json:"expires_in"`
		Scope        string `json:"scope"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return credstore.Token{}, fmt.Errorf("could not parse the token response: %w", err)
	}
	tok := credstore.Token{
		AccessToken:  out.AccessToken,
		RefreshToken: out.RefreshToken,
		IDToken:      out.IDToken,
	}
	if out.ExpiresIn > 0 {
		tok.Expires = time.Now().Add(time.Duration(out.ExpiresIn) * time.Second)
	}
	if out.Scope != "" {
		tok.Scopes = strings.Fields(out.Scope)
	}
	return tok, nil
}

func condense(raw []byte) string {
	s := strings.TrimSpace(string(raw))
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > 300 {
		s = s[:297] + "..."
	}
	return s
}

func writePage(w http.ResponseWriter, status int, title, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	fmt.Fprintf(w, callbackPage, title, title, message)
}

const callbackPage = `<!doctype html>
<html><head><meta charset="utf-8"><title>%s</title>
<style>
 :root{color-scheme:light dark}
 body{font:16px/1.6 ui-sans-serif,system-ui,-apple-system,sans-serif;
      display:grid;place-items:center;min-height:100vh;margin:0;
      background:#fafaf9;color:#1c1917}
 @media (prefers-color-scheme:dark){body{background:#1c1917;color:#e7e5e4}}
 .card{max-width:32rem;padding:2rem;text-align:center}
 h1{font-size:1.25rem;margin:0 0 .5rem}
 p{margin:0;opacity:.75}
</style></head>
<body><div class="card"><h1>%s</h1><p>%s</p></div></body></html>
`
