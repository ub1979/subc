package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// EventKind discriminates a stream event.
type EventKind string

const (
	// EventStart is emitted once, before any content, as soon as the upstream
	// has accepted the request. It carries the resolved model id.
	EventStart EventKind = "start"
	// EventTextDelta carries a chunk of assistant text.
	EventTextDelta EventKind = "text_delta"
	// EventThinkingDelta carries a chunk of reasoning text, when the provider
	// exposes it and the config allows forwarding it.
	EventThinkingDelta EventKind = "thinking_delta"
	// EventToolCallStart announces a tool call; Args is usually empty here.
	EventToolCallStart EventKind = "tool_call_start"
	// EventToolCallDelta carries a chunk of the tool call's JSON arguments.
	EventToolCallDelta EventKind = "tool_call_delta"
	// EventToolCallEnd closes a tool call.
	EventToolCallEnd EventKind = "tool_call_end"
	// EventUsage reports token accounting; may arrive at any point.
	EventUsage EventKind = "usage"
	// EventDone is the final event of a successful turn.
	EventDone EventKind = "done"
	// EventError terminates the stream. No further events follow.
	EventError EventKind = "error"
)

// Event is one item on a provider stream.
type Event struct {
	Kind EventKind

	Model string // EventStart

	Text string // EventTextDelta, EventThinkingDelta

	// Tool call events. Index is stable per call within a turn.
	Index      int
	ToolCallID string
	ToolName   string
	ArgsDelta  string

	Usage      Usage      // EventUsage, EventDone
	StopReason StopReason // EventDone

	Err error // EventError
}

// Stream is a provider's response. Callers must drain it to completion or
// cancel the context, and must call Close exactly once.
type Stream interface {
	// Events returns the channel of events. It is closed after EventDone or
	// EventError, whichever comes first.
	Events() <-chan Event
	// Close releases upstream resources. Safe to call more than once.
	Close() error
}

// Error is a provider error carrying enough detail for an API surface to pick
// a sensible HTTP status and error body.
type Error struct {
	// Status is the HTTP status the surface should return.
	Status int
	// Code is a stable machine-readable identifier, e.g. "rate_limit_exceeded".
	Code string
	// Type is the coarse class, e.g. "authentication_error".
	Type string
	// Message is human-readable.
	Message string
	// Provider is the adapter that produced this, for logging.
	Provider string
	// Retryable hints that the same request may succeed later.
	Retryable bool
	// Upstream is the raw upstream body, kept for debug logging only.
	Upstream string

	wrapped error
}

func (e *Error) Error() string {
	var b strings.Builder
	if e.Provider != "" {
		fmt.Fprintf(&b, "%s: ", e.Provider)
	}
	if e.Code != "" {
		fmt.Fprintf(&b, "[%s] ", e.Code)
	}
	b.WriteString(e.Message)
	return b.String()
}

func (e *Error) Unwrap() error { return e.wrapped }

func Errorf(status int, code, format string, a ...any) *Error {
	return &Error{Status: status, Code: code, Message: fmt.Sprintf(format, a...)}
}

func Wrap(err error, status int, code, msg string) *Error {
	return &Error{Status: status, Code: code, Message: msg, wrapped: err}
}

// AsError extracts a *Error, synthesising a 500 for anything unrecognised.
func AsError(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	if errors.Is(err, context.Canceled) {
		return &Error{Status: 499, Code: "request_cancelled", Type: "cancelled", Message: "request cancelled by client"}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &Error{Status: 504, Code: "timeout", Type: "timeout_error", Message: "upstream timed out", Retryable: true}
	}
	return &Error{Status: 500, Code: "internal_error", Type: "api_error", Message: err.Error(), wrapped: err}
}

// chanStream is the common Stream implementation used by every adapter.
type chanStream struct {
	ch     chan Event
	cancel context.CancelFunc
	closer func() error
	done   chan struct{}
}

// NewStream returns a Stream plus an emit function and a finish function for
// the producing goroutine. emit returns false once the consumer has gone away,
// which is the adapter's signal to stop reading upstream.
func NewStream(ctx context.Context, cancel context.CancelFunc, closer func() error) (Stream, func(Event) bool, func()) {
	s := &chanStream{
		ch:     make(chan Event, 32),
		cancel: cancel,
		closer: closer,
		done:   make(chan struct{}),
	}
	emit := func(ev Event) bool {
		select {
		case s.ch <- ev:
			return true
		case <-ctx.Done():
			return false
		case <-s.done:
			return false
		}
	}
	finish := func() { close(s.ch) }
	return s, emit, finish
}

func (s *chanStream) Events() <-chan Event { return s.ch }

func (s *chanStream) Close() error {
	select {
	case <-s.done:
		return nil
	default:
		close(s.done)
	}
	if s.cancel != nil {
		s.cancel()
	}
	if s.closer != nil {
		return s.closer()
	}
	return nil
}

// ErrorStream returns an already-failed stream, so adapters can report setup
// failures through the same path as mid-stream failures.
func ErrorStream(err error) Stream {
	ch := make(chan Event, 1)
	ch <- Event{Kind: EventError, Err: err}
	close(ch)
	return &staticStream{ch: ch}
}

type staticStream struct{ ch chan Event }

func (s *staticStream) Events() <-chan Event { return s.ch }
func (s *staticStream) Close() error         { return nil }
