// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/oauth/testhelp_test.go
// Purpose       : Shared request-decoding helper for the sign-in flow tests
// =============================================================================

package oauth

import (
	// ===============================
	// standard library
	"encoding/json"
	"net/http"
)

// =============================================================================
//  decodeJSON - reads a JSON request body in the stand-in provider
// =============================================================================

func decodeJSON(r *http.Request, v any) error {
	// ===============================
	// streaming off the body rather than reading it whole keeps the helper
	// usable for any request shape a test's fake provider is handed
	return json.NewDecoder(r.Body).Decode(v)
}
