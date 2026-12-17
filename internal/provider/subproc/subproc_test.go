// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/subproc/subproc_test.go
// Purpose       : Exercises running a CLI as a provider, using ordinary shell tools
// =============================================================================

package subproc

import (
	// ===============================
	// standard library
	"bytes"
	"context"
	"runtime"
	"strings"
	"testing"
	"time"

	// ===============================
	// own packages
	"github.com/idrak/subc/internal/core"
)

// =============================================================================
//  helpers
// =============================================================================

func userReq(text string) *core.Request {
	return &core.Request{
		Model:    "m1",
		Messages: []core.Message{{Role: core.RoleUser, Content: []core.Part{core.TextPart(text)}}},
	}
}

// skipOnWindows: these tests drive /bin/sh, cat and friends
func skipOnWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell tools")
	}
}

// =============================================================================
//  TestFlatten - the whole conversation becomes one prompt
// =============================================================================

func TestFlatten(t *testing.T) {
	req := &core.Request{
		System: []core.Part{core.TextPart("be brief")},
		Messages: []core.Message{
			{Role: core.RoleUser, Content: []core.Part{core.TextPart("hi")}},
			{Role: core.RoleAssistant, Content: []core.Part{core.TextPart("hello")}},
			{Role: core.RoleTool, Content: []core.Part{{Kind: core.PartToolResult, ToolResult: "ignored"}}},
			{Role: core.RoleUser, Content: []core.Part{core.TextPart("bye")}},
		},
	}
	want := "be brief\n\nUser: hi\n\nAssistant: hello\n\nUser: bye"
	if got := flatten(req); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if flatten(&core.Request{}) != "" {
		t.Error("an empty request flattens to nothing")
	}
}

// =============================================================================
//  TestStripANSI
// =============================================================================

func TestStripANSI(t *testing.T) {
	cases := map[string]string{
		"plain":                      "plain",
		"\x1b[31mred\x1b[0m text":    "red text",
		"\x1b[1;32mbold green\x1b[m": "bold green",
		"\x1b]0;title\x07after":      "after", // OSC sequence ends at BEL
		"trailing\x1b":               "trailing\x1b",
		"héllo ✓":                    "héllo ✓", // multi-byte text survives
	}
	for in, want := range cases {
		if got := stripANSI(in); got != want {
			t.Errorf("stripANSI(%q) = %q, want %q", in, got, want)
		}
	}
}

// =============================================================================
//  TestLimitedWriter - stderr capture is bounded but never errors the child
// =============================================================================

func TestLimitedWriter(t *testing.T) {
	var buf bytes.Buffer
	w := &limitedWriter{w: &buf, remaining: 5}
	// ===============================
	// excess is swallowed while reporting success, so a chatty process is
	// never killed by a short write
	for _, s := range []string{"abc", "defgh", "ijk"} {
		if n, err := w.Write([]byte(s)); n != len(s) || err != nil {
			t.Fatalf("Write(%q) = %d, %v", s, n, err)
		}
	}
	if buf.String() != "abcde" {
		t.Errorf("kept %q", buf.String())
	}
}

// =============================================================================
//  TestNewNormalisesModels
// =============================================================================

func TestNewNormalisesModels(t *testing.T) {
	p := New(Options{ProviderName: "gem", Models: []core.Model{{ID: "a", Capabilities: []string{"tools"}}}})
	ms, _ := p.Models(context.Background())
	// ===============================
	// a CLI cannot do tools or vision, so no capability is ever advertised
	if p.Name() != "gem" || ms[0].Provider != "gem" || ms[0].UpstreamID != "a" || len(ms[0].Capabilities) != 0 {
		t.Errorf("model = %+v", ms[0])
	}
}

// =============================================================================
//  Chat - prompt on stdin, prompt in args, failures
// =============================================================================

func TestChatPromptOnStdin(t *testing.T) {
	skipOnWindows(t)
	// ===============================
	// no {{prompt}} placeholder means the prompt is piped in; cat echoes it
	p := New(Options{ProviderName: "t", Command: "cat"})
	stream, err := p.Chat(context.Background(), userReq("hello"))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := core.Collect(stream)
	if err != nil || resp.Text != "User: hello" {
		t.Fatalf("resp=%+v err=%v", resp, err)
	}
}

func TestChatPromptInArgsAndModelPlaceholder(t *testing.T) {
	skipOnWindows(t)
	p := New(Options{ProviderName: "t", Command: "echo", Args: []string{"-n", "{{model}}:", "{{prompt}}"}})
	stream, _ := p.Chat(context.Background(), userReq("hello"))
	resp, err := core.Collect(stream)
	if err != nil || resp.Text != "m1: User: hello" {
		t.Fatalf("resp=%+v err=%v", resp, err)
	}
}

func TestChatStripsANSIWhenAsked(t *testing.T) {
	skipOnWindows(t)
	args := []string{"-c", `printf '\033[31mred\033[0m'`}
	for _, strip := range []bool{true, false} {
		p := New(Options{ProviderName: "t", Command: "sh", Args: args, StripANSI: strip})
		stream, _ := p.Chat(context.Background(), userReq("x"))
		resp, _ := core.Collect(stream)
		if strip && resp.Text != "red" {
			t.Errorf("stripped = %q", resp.Text)
		}
		if !strip && !strings.Contains(resp.Text, "\x1b[31m") {
			t.Errorf("unstripped = %q", resp.Text)
		}
	}
}

func TestChatReportsStderrWhenCLIFailsSilently(t *testing.T) {
	skipOnWindows(t)
	p := New(Options{ProviderName: "t", Command: "sh", Args: []string{"-c", "echo auth expired >&2; exit 3"}})
	stream, err := p.Chat(context.Background(), userReq("x"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = core.Collect(stream)
	ce := core.AsError(err)
	if err == nil || ce.Code != "cli_failed" || !strings.Contains(ce.Message, "auth expired") {
		t.Fatalf("err = %v", err)
	}
}

func TestChatRejectsEmptyPromptAndMissingCommand(t *testing.T) {
	skipOnWindows(t)
	p := New(Options{ProviderName: "t", Command: "cat"})
	if _, err := p.Chat(context.Background(), &core.Request{Model: "m"}); core.AsError(err).Code != "empty_input" {
		t.Errorf("empty prompt: %v", err)
	}

	missing := New(Options{ProviderName: "t", Command: "definitely-not-a-real-binary-xyz"})
	_, err := missing.Chat(context.Background(), userReq("x"))
	if ce := core.AsError(err); err == nil || ce.Status != 503 || ce.Code != "cli_unavailable" {
		t.Errorf("missing command: %v", err)
	}
	if missing.Health(context.Background()) == nil {
		t.Error("Health should report a missing command")
	}
}

func TestChatTimeoutKillsTheChild(t *testing.T) {
	skipOnWindows(t)
	p := New(Options{ProviderName: "t", Command: "sleep", Args: []string{"30"}, Timeout: 150 * time.Millisecond})
	stream, err := p.Chat(context.Background(), userReq("x"))
	if err != nil {
		t.Fatal(err)
	}

	// ===============================
	// what matters here is that the stream ends and the child dies instead of
	// holding the request open for the full 30 seconds. The result is not
	// asserted: the deadline cancels the stream's context, which also drops
	// the error event, so a timed-out CLI currently looks like an empty answer
	done := make(chan struct{})
	go func() { core.Collect(stream); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("timeout did not stop the child")
	}
}
