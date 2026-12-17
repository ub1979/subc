// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/anthropic/chat_test.go
// Purpose       : Exercises whole Claude turns against a fake Messages backend
// =============================================================================

package anthropic

import (
	// ===============================
	// standard library
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/core"
)

// =============================================================================
//  helpers
// =============================================================================

// simpleReq is the smallest valid request
func simpleReq() *core.Request {
	return &core.Request{
		Model:    "claude-sonnet-4-5",
		Messages: []core.Message{{Role: core.RoleUser, Content: []core.Part{core.TextPart("hi")}}},
	}
}

// sseBackend serves the given data lines as one flushed event stream
func sseBackend(t *testing.T, lines []string, inspect func(*http.Request)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if inspect != nil {
			inspect(r)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		f := w.(http.Flusher)
		for _, l := range lines {
			w.Write([]byte("data: " + l + "\n\n"))
			f.Flush()
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// =============================================================================
//  TestChatTranslatesUpstreamStream - text, tool call, thinking, usage
// =============================================================================

func TestChatTranslatesUpstreamStream(t *testing.T) {
	var gotKey, gotVersion, gotAuth, gotPath string
	srv := sseBackend(t, []string{
		`{"type":"message_start","message":{"model":"m","usage":{"input_tokens":12,"cache_read_input_tokens":5}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"thinking"}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"hm"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"text"}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Hello"}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":" world"}}`,
		`{"type":"content_block_stop","index":1}`,
		// the tool block has upstream index 2 but must become canonical index 0
		`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_1","name":"calc"}}`,
		`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"e\":"}}`,
		`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"\"2+2\"}"}}`,
		`{"type":"content_block_stop","index":2}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":9}}`,
		`{"type":"message_stop"}`,
	}, func(r *http.Request) {
		gotKey, gotVersion = r.Header.Get("x-api-key"), r.Header.Get("anthropic-version")
		gotAuth, gotPath = r.Header.Get("Authorization"), r.URL.Path
	})

	p := New(Options{BaseURL: srv.URL + "/", APIKey: "sk-test"})
	stream, err := p.Chat(context.Background(), simpleReq())
	if err != nil {
		t.Fatal(err)
	}
	resp, err := core.Collect(stream)
	if err != nil {
		t.Fatal(err)
	}

	// ===============================
	// an API key goes in x-api-key, never as a bearer token, and the trailing
	// slash on BaseURL must not double up in the path
	if gotKey != "sk-test" || gotAuth != "" || gotVersion != apiVersion || gotPath != "/v1/messages" {
		t.Errorf("headers key=%q auth=%q version=%q path=%q", gotKey, gotAuth, gotVersion, gotPath)
	}
	if resp.Text != "Hello world" || resp.Thinking != "hm" {
		t.Errorf("text=%q thinking=%q", resp.Text, resp.Thinking)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].ID != "toolu_1" || resp.ToolCalls[0].Args != `{"e":"2+2"}` {
		t.Errorf("tool calls = %+v", resp.ToolCalls)
	}
	if resp.StopReason != core.StopToolUse {
		t.Errorf("stop = %q", resp.StopReason)
	}
	if resp.Usage.InputTokens != 12 || resp.Usage.CachedInputTokens != 5 || resp.Usage.OutputTokens != 9 {
		t.Errorf("usage = %+v", resp.Usage)
	}
}

// =============================================================================
//  TestChatStopReasons - upstream reasons map onto the canonical set
// =============================================================================

func TestChatStopReasons(t *testing.T) {
	cases := map[string]core.StopReason{
		"end_turn":   core.StopEnd,
		"max_tokens": core.StopLength,
		"refusal":    core.StopFiltered,
		"something":  core.StopEnd,
	}
	for upstream, want := range cases {
		srv := sseBackend(t, []string{
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"x"}}`,
			`{"type":"message_delta","delta":{"stop_reason":"` + upstream + `"},"usage":{"output_tokens":1}}`,
			`{"type":"message_stop"}`,
		}, nil)
		stream, err := New(Options{BaseURL: srv.URL, APIKey: "k"}).Chat(context.Background(), simpleReq())
		if err != nil {
			t.Fatal(err)
		}
		resp, err := core.Collect(stream)
		if err != nil || resp.StopReason != want {
			t.Errorf("%s: stop=%v err=%v, want %q", upstream, resp, err, want)
		}
	}
}

// =============================================================================
//  TestChatRejectsTruncatedStream - EOF before a stop reason is an error
// =============================================================================

func TestChatRejectsTruncatedStream(t *testing.T) {
	srv := sseBackend(t, []string{
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"partial"}}`,
	}, nil)
	stream, err := New(Options{BaseURL: srv.URL, APIKey: "k"}).Chat(context.Background(), simpleReq())
	if err != nil {
		t.Fatal(err)
	}
	_, err = core.Collect(stream)
	if ce := core.AsError(err); err == nil || ce.Code != "incomplete_stream" {
		t.Fatalf("err = %v", err)
	}
}

// =============================================================================
//  TestChatSurfacesInStreamError - an "error" event ends the turn with its text
// =============================================================================

func TestChatSurfacesInStreamError(t *testing.T) {
	srv := sseBackend(t, []string{
		`{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`,
	}, nil)
	stream, _ := New(Options{BaseURL: srv.URL, APIKey: "k"}).Chat(context.Background(), simpleReq())
	_, err := core.Collect(stream)
	ce := core.AsError(err)
	if err == nil || ce.Code != "overloaded_error" || ce.Message != "Overloaded" {
		t.Fatalf("err = %v", err)
	}
}

// =============================================================================
//  TestChatSkipsUnparsableEvents - noise on the wire must not kill the turn
// =============================================================================

func TestChatSkipsUnparsableEvents(t *testing.T) {
	srv := sseBackend(t, []string{
		`not json at all`,
		`{"type":"ping"}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ok"}}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}`,
	}, nil)
	stream, _ := New(Options{BaseURL: srv.URL, APIKey: "k"}).Chat(context.Background(), simpleReq())
	resp, err := core.Collect(stream)
	if err != nil || resp.Text != "ok" {
		t.Fatalf("resp=%+v err=%v", resp, err)
	}
}

// =============================================================================
//  TestChatSurfacesUpstreamStatus - HTTP failures keep status and message
// =============================================================================

func TestChatSurfacesUpstreamStatus(t *testing.T) {
	cases := []struct {
		status    int
		body      string
		code, msg string
		retry     bool
	}{
		{429, `{"error":{"type":"rate_limit_error","message":"slow down"}}`, "rate_limit_error", "slow down", true},
		{529, `{"error":{"type":"overloaded_error","message":"busy"}}`, "overloaded_error", "busy", true},
		{400, `{"error":{"type":"invalid_request_error","message":"bad"}}`, "invalid_request_error", "bad", false},
		// a non-JSON body still yields a usable message and a synthesised code
		{500, `upstream exploded`, "http_500", "upstream exploded", true},
		{403, ``, "http_403", "Forbidden", false},
	}
	for _, c := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(c.status)
			io.WriteString(w, c.body)
		}))
		_, err := New(Options{BaseURL: srv.URL, APIKey: "k"}).Chat(context.Background(), simpleReq())
		srv.Close()
		ce := core.AsError(err)
		if err == nil || ce.Status != c.status || ce.Code != c.code || ce.Message != c.msg || ce.Retryable != c.retry {
			t.Errorf("status %d: err = %+v", c.status, ce)
		}
	}
}

// =============================================================================
//  TestChatUnreachableBackend
// =============================================================================

func TestChatUnreachableBackend(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // nothing listens here any more

	_, err := New(Options{BaseURL: url, APIKey: "k"}).Chat(context.Background(), simpleReq())
	if ce := core.AsError(err); err == nil || ce.Status != 502 || ce.Code != "upstream_unreachable" {
		t.Fatalf("err = %v", err)
	}
}

// =============================================================================
//  TestChatEmptyRequestNeverReachesUpstream
// =============================================================================

func TestChatEmptyRequestNeverReachesUpstream(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
	}))
	defer srv.Close()

	_, err := New(Options{BaseURL: srv.URL, APIKey: "k"}).Chat(context.Background(), &core.Request{Model: "m"})
	if err == nil || atomic.LoadInt32(&hits) != 0 {
		t.Fatalf("err=%v hits=%d", err, hits)
	}
}

// =============================================================================
//  TestChatBodyShape - what actually goes upstream
// =============================================================================

func TestChatBodyShape(t *testing.T) {
	var body string
	srv := sseBackend(t, []string{
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}`,
	}, func(r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = string(b)
	})
	stream, _ := New(Options{BaseURL: srv.URL, APIKey: "k"}).Chat(context.Background(), simpleReq())
	if _, err := core.Collect(stream); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"stream":true`, `"model":"claude-sonnet-4-5"`, `"max_tokens":8192`} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %s: %s", want, body)
		}
	}
	// ===============================
	// an API-key request carries no Claude Code preamble
	if strings.Contains(body, claudeCodePreamble) {
		t.Error("API-key request must not carry the OAuth preamble")
	}
}

// =============================================================================
//  OAuth path - credential on disk, 401 triggers one refresh and one retry
// =============================================================================

// writeCreds writes a subc credential file holding a Claude credential
func writeCreds(t *testing.T, access string) string {
	t.Helper()
	return writeCredsExpiring(t, access, time.Now().Add(time.Hour))
}

// writeCredsExpiring is writeCreds with a chosen expiry, so a test can hand
// the adapter a token that is already spent
func writeCredsExpiring(t *testing.T, access string, exp time.Time) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "credentials.json")
	body := `{"version":1,"credentials":{"claude":{"access_token":"` + access +
		`","refresh_token":"r1","expires_at":` + strconv.FormatInt(exp.Unix(), 10) + `}}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// rewriteTransport answers the hard-coded OAuth token URL itself and sends
// everything else to the real transport, so refresh can be tested offline
type rewriteTransport struct {
	refreshHits *int32
	newToken    string
}

func (rt rewriteTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host == "console.anthropic.com" {
		atomic.AddInt32(rt.refreshHits, 1)
		rec := httptest.NewRecorder()
		rec.WriteString(`{"access_token":"` + rt.newToken + `","refresh_token":"r2","expires_in":3600}`)
		return rec.Result(), nil
	}
	return http.DefaultTransport.RoundTrip(r)
}

func TestChatOAuthSendsBearerAndPreamble(t *testing.T) {
	var auth, beta, body string
	srv := sseBackend(t, []string{
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}`,
	}, func(r *http.Request) {
		auth, beta = r.Header.Get("Authorization"), r.Header.Get("anthropic-beta")
		b, _ := io.ReadAll(r.Body)
		body = string(b)
	})
	p := New(Options{BaseURL: srv.URL, CredentialsPath: writeCreds(t, "tok-a")})
	stream, err := p.Chat(context.Background(), simpleReq())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := core.Collect(stream); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer tok-a" || beta != oauthBeta {
		t.Errorf("auth=%q beta=%q", auth, beta)
	}
	if !strings.Contains(body, claudeCodePreamble) {
		t.Error("OAuth request must carry the preamble")
	}
}

func TestChatRefreshesExpiredTokenBeforeSending(t *testing.T) {
	var refreshHits int32
	var auth string
	srv := sseBackend(t, []string{
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}`,
	}, func(r *http.Request) { auth = r.Header.Get("Authorization") })

	// ===============================
	// a token that is already spent must be renewed before the first request,
	// so upstream never sees it
	credPath := writeCredsExpiring(t, "tok-old", time.Now().Add(-time.Hour))
	p := New(Options{
		BaseURL:         srv.URL,
		CredentialsPath: credPath,
		HTTPClient:      &http.Client{Transport: rewriteTransport{&refreshHits, "tok-new"}},
	})
	stream, err := p.Chat(context.Background(), simpleReq())
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if _, err := core.Collect(stream); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer tok-new" || atomic.LoadInt32(&refreshHits) != 1 {
		t.Errorf("auth=%q refresh=%d", auth, refreshHits)
	}

	// ===============================
	// the refreshed credential is persisted for the next process
	saved, _ := os.ReadFile(credPath)
	if !strings.Contains(string(saved), "tok-new") {
		t.Errorf("refreshed token not written back: %s", saved)
	}
}

func TestChatRetriesOnceWhenTokenRotatedUnderneath(t *testing.T) {
	var upstreamHits int32
	var credPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&upstreamHits, 1)
		if r.Header.Get("Authorization") != "Bearer tok-rotated" {
			// ===============================
			// simulates the vendor CLI refreshing the credential on disk while
			// this process still holds the old token
			os.WriteFile(credPath, []byte(`{"version":1,"credentials":{"claude":{"access_token":"tok-rotated","refresh_token":"r2","expires_at":`+
				strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)+`}}}`), 0o600)
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"error":{"type":"authentication_error","message":"expired"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: "+`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}`+"\n\n")
	}))
	defer srv.Close()

	credPath = writeCreds(t, "tok-old")
	stream, err := New(Options{BaseURL: srv.URL, CredentialsPath: credPath}).Chat(context.Background(), simpleReq())
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if _, err := core.Collect(stream); err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(&upstreamHits) != 2 {
		t.Errorf("upstream hits = %d, want 2 (one rejection, one retry)", upstreamHits)
	}
}

func TestChatDoesNotRetryTwiceOn401(t *testing.T) {
	var upstreamHits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&upstreamHits, 1)
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"error":{"type":"authentication_error","message":"nope"}}`)
	}))
	defer srv.Close()

	_, err := New(Options{BaseURL: srv.URL, CredentialsPath: writeCreds(t, "tok-old")}).Chat(context.Background(), simpleReq())
	if ce := core.AsError(err); err == nil || ce.Status != 401 {
		t.Fatalf("err = %v", err)
	}
	// ===============================
	// one retry, then give up; looping here would hammer upstream
	if atomic.LoadInt32(&upstreamHits) != 2 {
		t.Errorf("upstream hits = %d, want 2", upstreamHits)
	}
}

func TestAPIKey401IsNotRetried(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	_, err := New(Options{BaseURL: srv.URL, APIKey: "bad"}).Chat(context.Background(), simpleReq())
	if err == nil || atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("err=%v hits=%d", err, hits)
	}
}

// =============================================================================
//  Provider surface - identity, catalogue, health
// =============================================================================

func TestProviderIdentityAndModels(t *testing.T) {
	p := New(Options{APIKey: "k"})
	if p.Name() != "claude" {
		t.Fatalf("name = %q", p.Name())
	}
	ms, err := p.Models(context.Background())
	if err != nil || len(ms) == 0 {
		t.Fatalf("models = %v err=%v", ms, err)
	}
	for _, m := range ms {
		if m.Provider != "claude" || m.UpstreamID == "" {
			t.Errorf("model not normalised: %+v", m)
		}
	}

	// ===============================
	// configured models replace the built-in catalogue, and get normalised
	custom := New(Options{APIKey: "k", Models: []core.Model{{ID: "mine"}}})
	ms, _ = custom.Models(context.Background())
	if len(ms) != 1 || ms[0].UpstreamID != "mine" {
		t.Fatalf("custom = %+v", ms)
	}
}

func TestHealth(t *testing.T) {
	// ===============================
	// an API key needs no credential lookup at all
	if err := New(Options{APIKey: "k"}).Health(context.Background()); err != nil {
		t.Fatal(err)
	}
	// ===============================
	// a stored, unexpired credential is healthy without any network call
	if err := New(Options{CredentialsPath: writeCreds(t, "t")}).Health(context.Background()); err != nil {
		t.Fatal(err)
	}
}
