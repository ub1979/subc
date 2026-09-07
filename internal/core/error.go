// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/core/error.go
// Purpose       : Carries a provider failure in terms an API surface can answer with
// =============================================================================

package core

// ===============================
// standard library
import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// =============================================================================
//  Error - a provider failure, described well enough to answer a client with
// =============================================================================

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

	// ================================================
	// unexported so the upstream cause travels with the error for errors.Is
	// and errors.As without ever being serialised to a client
	wrapped error
}

// =============================================================================
//  Error.Error - the one-line form written to logs
// =============================================================================

// Error renders the provider, code and message as a single log line.
func (e *Error) Error() string {
	// ===============================
	// assembled rather than formatted in one call because the provider and
	// code are both optional, and empty brackets read as a bug
	var b strings.Builder

	// ===============================
	// naming the adapter first is what makes a log line searchable when
	// several providers are failing at once
	if e.Provider != "" {
		fmt.Fprintf(&b, "%s: ", e.Provider)
	}

	// ===============================
	// the code is the stable half, so it is bracketed for machine grepping
	if e.Code != "" {
		fmt.Fprintf(&b, "[%s] ", e.Code)
	}

	// ===============================
	// the human-readable part always comes last
	b.WriteString(e.Message)
	return b.String()
}

// =============================================================================
//  Error.Unwrap - exposes the cause to errors.Is and errors.As
// =============================================================================

// Unwrap returns the wrapped cause, if any.
func (e *Error) Unwrap() error { return e.wrapped }

// =============================================================================
//  Errorf - builds a fresh Error with a formatted message
// =============================================================================

// Errorf builds an Error with the given status, code and formatted message.
func Errorf(status int, code, format string, a ...any) *Error {
	// ===============================
	// no cause to carry: this is a failure this process decided on, not one
	// it received
	return &Error{Status: status, Code: code, Message: fmt.Sprintf(format, a...)}
}

// =============================================================================
//  Wrap - attaches a status and code to an error that came from elsewhere
// =============================================================================

// Wrap turns an existing error into an Error while preserving the cause.
func Wrap(err error, status int, code, msg string) *Error {
	// ===============================
	// keeping the cause means a caller can still match on the original
	// sentinel while the surface answers with our status
	return &Error{Status: status, Code: code, Message: msg, wrapped: err}
}

// =============================================================================
//  AsError - the single funnel every surface uses to turn an error into a reply
// =============================================================================

// AsError extracts a *Error, synthesising a 500 for anything unrecognised.
func AsError(err error) *Error {
	// ===============================
	// an error that already carries a status was classified by whoever knew
	// best, so it is passed through untouched
	var e *Error
	if errors.As(err, &e) {
		return e
	}

	// ===============================
	// the client hung up, so nothing is wrong upstream and 499 keeps this out
	// of the error budget
	if errors.Is(err, context.Canceled) {
		return &Error{Status: 499, Code: "request_cancelled", Type: "cancelled", Message: "request cancelled by client"}
	}

	// ===============================
	// a deadline is the one failure worth retrying automatically, so it is
	// marked as such rather than lumped in with the 500s
	if errors.Is(err, context.DeadlineExceeded) {
		return &Error{Status: 504, Code: "timeout", Type: "timeout_error", Message: "upstream timed out", Retryable: true}
	}

	// ===============================
	// anything unclassified is our bug until proven otherwise, so it reports
	// a 500 and keeps the cause for the log
	return &Error{Status: 500, Code: "internal_error", Type: "api_error", Message: err.Error(), wrapped: err}
}
