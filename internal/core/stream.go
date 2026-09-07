// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/core/stream.go
// Purpose       : The streaming contract every adapter produces and every caller drains
// =============================================================================

package core

// ===============================
// standard library
import "context"

// =============================================================================
//  Stream - a provider's response, delivered as it arrives
// =============================================================================

// Stream is a provider's response. Callers must drain it to completion or
// cancel the context, and must call Close exactly once.
type Stream interface {
	// Events returns the channel of events. It is closed after EventDone or
	// EventError, whichever comes first.
	Events() <-chan Event
	// Close releases upstream resources. Safe to call more than once.
	Close() error
}

// =============================================================================
//  chanStream - the common Stream implementation used by every adapter
// =============================================================================

// chanStream is the common Stream implementation used by every adapter.
type chanStream struct {
	// ================================================
	// ch carries the events; cancel and closer are the two halves of tearing
	// the upstream down, and done is what tells a blocked producer to give up
	ch     chan Event
	cancel context.CancelFunc
	closer func() error
	done   chan struct{}
}

// =============================================================================
//  NewStream - wires a producing goroutine to a consuming caller
// =============================================================================

// NewStream returns a Stream plus an emit function and a finish function for
// the producing goroutine. emit returns false once the consumer has gone away,
// which is the adapter's signal to stop reading upstream.
func NewStream(ctx context.Context, cancel context.CancelFunc, closer func() error) (Stream, func(Event) bool, func()) {
	// ===============================
	// the buffer lets an adapter run a little ahead of a slow consumer, which
	// keeps the upstream socket draining instead of stalling
	s := &chanStream{
		ch:     make(chan Event, 32),
		cancel: cancel,
		closer: closer,
		done:   make(chan struct{}),
	}

	// ================================================
	// emit is the producer's only way onto the channel, so it is also the
	// only place that can notice the consumer has walked away
	emit := func(ev Event) bool {
		// ===============================
		// a send that would block is abandoned the moment the request is
		// cancelled or the stream is closed, so the producer never leaks
		select {
		case s.ch <- ev:
			return true
		case <-ctx.Done():
			return false
		case <-s.done:
			return false
		}
	}

	// ===============================
	// closing the channel is what ends the consumer's range loop, so it is
	// the producer's responsibility and nobody else's
	finish := func() { close(s.ch) }

	// ===============================
	// hand back the three halves of the contract
	return s, emit, finish
}

// =============================================================================
//  chanStream.Events - the read side handed to the consumer
// =============================================================================

// Events returns the receive-only channel the producer writes to.
func (s *chanStream) Events() <-chan Event { return s.ch }

// =============================================================================
//  chanStream.Close - releases the upstream, however many times it is called
// =============================================================================

// Close releases upstream resources. Safe to call more than once.
func (s *chanStream) Close() error {
	// ===============================
	// done is closed exactly once; a second Close is a no-op because callers
	// legitimately close in a defer as well as on the error path
	select {
	case <-s.done:
		return nil
	default:
		close(s.done)
	}

	// ===============================
	// cancelling first unblocks the adapter's in-flight read before we ask it
	// to tidy up
	if s.cancel != nil {
		s.cancel()
	}

	// ===============================
	// the closer is the adapter's own teardown, and its error is the only one
	// worth reporting from here
	if s.closer != nil {
		return s.closer()
	}

	// ===============================
	// nothing to release
	return nil
}

// =============================================================================
//  ErrorStream - reports a setup failure through the normal stream path
// =============================================================================

// ErrorStream returns an already-failed stream, so adapters can report setup
// failures through the same path as mid-stream failures.
func ErrorStream(err error) Stream {
	// ===============================
	// the buffer of one lets the event be queued without a goroutine, so the
	// channel can be closed before the caller has even looked at it
	ch := make(chan Event, 1)
	ch <- Event{Kind: EventError, Err: err}
	close(ch)

	// ===============================
	// there is no upstream behind this stream, so it needs none of the
	// teardown machinery chanStream carries
	return &staticStream{ch: ch}
}

// =============================================================================
//  staticStream - a Stream whose events were all decided before it existed
// =============================================================================

// staticStream serves a pre-filled, already-closed channel.
type staticStream struct{ ch chan Event }

// =============================================================================
//  staticStream.Events - hands over the pre-filled channel
// =============================================================================

// Events returns the pre-filled, already-closed channel.
func (s *staticStream) Events() <-chan Event { return s.ch }

// =============================================================================
//  staticStream.Close - nothing was ever acquired, so nothing is released
// =============================================================================

// Close satisfies Stream; a static stream owns no upstream resources.
func (s *staticStream) Close() error { return nil }
