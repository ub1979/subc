// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/openaiapi/errors.go
// Purpose       : Writes this surface's JSON response and error bodies
// =============================================================================

package openaiapi

import (
	// ===============================
	// standard library
	"encoding/json"
	"net/http"

	// ===============================
	// own packages
	"github.com/idrak/subc/internal/core"
)

// =============================================================================
//  usageJSON - token counts in the shape OpenAI clients read them from
// =============================================================================

func usageJSON(u core.Usage) map[string]any {
	// ===============================
	// the three headline counts are always present, because clients that meter
	// spend read them unconditionally
	out := map[string]any{
		"prompt_tokens":     u.InputTokens,
		"completion_tokens": u.OutputTokens,
		"total_tokens":      u.InputTokens + u.OutputTokens,
	}

	// ===============================
	// the detail objects are omitted rather than zeroed, so a provider that
	// does not report caching is not mistaken for one that never caches
	if u.CachedInputTokens > 0 {
		out["prompt_tokens_details"] = map[string]any{"cached_tokens": u.CachedInputTokens}
	}
	if u.ReasoningTokens > 0 {
		out["completion_tokens_details"] = map[string]any{"reasoning_tokens": u.ReasoningTokens}
	}

	return out
}

// =============================================================================
//  errorBody - the error object OpenAI SDKs classify a failure from
// =============================================================================

func errorBody(e *core.Error) map[string]any {
	// ===============================
	// SDKs pick which exception to raise from the type string, so a missing
	// one is derived from the status rather than left blank
	t := e.Type
	if t == "" {
		switch {
		case e.Status == 401 || e.Status == 403:
			t = "authentication_error"
		case e.Status == 429:
			t = "rate_limit_error"
		case e.Status >= 500:
			t = "api_error"
		default:
			t = "invalid_request_error"
		}
	}

	// ===============================
	// param is always present and always null: this surface does not track
	// which field of the request was at fault, but clients dereference the key
	return map[string]any{
		"message": e.Message,
		"type":    t,
		"code":    e.Code,
		"param":   nil,
	}
}

// =============================================================================
//  writeError - sends a failure as a status code plus an error body
// =============================================================================

func writeError(w http.ResponseWriter, e *core.Error) {
	// ===============================
	// an unset or nonsensical status would make net/http panic or send a
	// success code for a failure, so anything out of range becomes a 500
	status := e.Status
	if status < 400 || status > 599 {
		status = 500
	}

	// ===============================
	// the error is wrapped in the envelope every OpenAI client unwraps
	writeJSON(w, status, map[string]any{"error": errorBody(e)})
}

// =============================================================================
//  writeJSON - the single place a non-streamed body is written
// =============================================================================

func writeJSON(w http.ResponseWriter, status int, v any) {
	// ===============================
	// the header has to be set before the status is written, or net/http sends
	// the default content type instead
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	// ===============================
	// the status line has already gone out, so a write failure here can no
	// longer be reported to the client
	_ = json.NewEncoder(w).Encode(v)
}
