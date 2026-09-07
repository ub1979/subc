// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/codex/errors.go
// Purpose       : Turns an upstream Codex error body into a typed core error
// =============================================================================

package codex

import (
	// ===============================
	// standard library
	"encoding/json"
	"net/http"
	"strings"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/core"
)

// =============================================================================
//  upstreamError - reads whatever the backend sent and classifies it
// =============================================================================

// upstreamError turns an error body into a typed core error, preserving the
// upstream code where there is one so callers can distinguish a rate limit
// from a bad request.
func upstreamError(status int, raw []byte) *core.Error {
	// ================================================
	// parse what we can
	// ================================================

	// ===============================
	// two shapes have been seen from this endpoint — the OpenAI `error` object
	// and a bare `detail` string — so both are declared and whichever arrives
	// is the one that gets filled in
	var parsed struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
			Code    string `json:"code"`
		} `json:"error"`
		Detail string `json:"detail"`
	}

	// ===============================
	// a body that is not JSON at all is a normal outcome here (gateways and
	// WAFs answer in HTML), so a decode failure is ignored rather than raised
	_ = json.Unmarshal(raw, &parsed)

	// ================================================
	// message: the most specific text available
	// ================================================

	// ===============================
	// the structured message is what an operator can actually act on
	msg := parsed.Error.Message

	// ===============================
	// falling back through the other shape before giving up on structure
	if msg == "" {
		msg = parsed.Detail
	}

	// ===============================
	// raw text is still better than nothing when a proxy answered instead of
	// the backend
	if msg == "" {
		msg = strings.TrimSpace(string(raw))
	}

	// ===============================
	// an empty body leaves only the status line to describe the failure
	if msg == "" {
		msg = http.StatusText(status)
	}

	// ================================================
	// code: keep the upstream one where it exists
	// ================================================

	// ===============================
	// the upstream code is more precise than anything we could infer, so it
	// wins whenever the backend bothered to send one
	code := parsed.Error.Code

	// ===============================
	// otherwise classify by status, because callers branch on the code and a
	// rate limit must not look like a generic failure
	if code == "" {
		switch status {
		case 401, 403:
			code = "authentication_error"
		case 429:
			code = "rate_limit_exceeded"
		default:
			code = "upstream_error"
		}
	}

	// ================================================
	// assemble
	// ================================================

	// ===============================
	// Retryable is the field the API surface acts on: throttling and server
	// faults are worth another attempt, a 400 never is. The raw body is
	// carried along so a debug log can show what the backend really said.
	return &core.Error{
		Status:    status,
		Code:      code,
		Type:      parsed.Error.Type,
		Message:   msg,
		Provider:  "codex",
		Retryable: status == 429 || status >= 500,
		Upstream:  string(raw),
	}
}
