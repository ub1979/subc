// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/anthropic/errors.go
// Purpose       : Turning an upstream Messages API refusal into a core error
// =============================================================================

package anthropic

import (
	// ===============================
	// standard library
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/core"
)

// =============================================================================
//  upstreamError - reads what the API said, with fallbacks when it said little
// =============================================================================

func upstreamError(status int, raw []byte) *core.Error {
	// ===============================
	// the documented shape of an Anthropic error body; anything else falls
	// through to the raw text below
	var parsed struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}

	// ===============================
	// a body that will not parse is not itself an error worth reporting, since
	// the status code alone still describes the failure
	_ = json.Unmarshal(raw, &parsed)

	// ================================================
	// pick the most specific message available
	// ================================================

	// ===============================
	// an intermediary can return HTML or plain text, in which case the whole
	// body is the best message there is, and an empty body leaves only the
	// status line
	msg := parsed.Error.Message
	if msg == "" {
		msg = strings.TrimSpace(string(raw))
	}
	if msg == "" {
		msg = http.StatusText(status)
	}

	// ===============================
	// clients switch on the code, so an unnamed failure still gets a stable
	// machine-readable one derived from the status
	code := parsed.Error.Type
	if code == "" {
		code = fmt.Sprintf("http_%d", status)
	}

	// ===============================
	// rate limits and server faults are worth trying again; a 4xx that is
	// neither will fail identically however often it is repeated, and the raw
	// body is carried along for the operator's logs
	return &core.Error{
		Status:    status,
		Code:      code,
		Type:      parsed.Error.Type,
		Message:   msg,
		Provider:  "claude",
		Retryable: status == 429 || status >= 500,
		Upstream:  string(raw),
	}
}
