// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/credstore/jwt.go
// Purpose       : Unverified reading of the hint claims an issuer puts in a JWT
// =============================================================================

package credstore

import (
	// ===============================
	// standard library
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
)

// =============================================================================
//  IDTokenAccount - the account and plan an OpenAI id_token was issued against
// =============================================================================

// IDTokenAccount reads the account id and plan an OpenAI id_token carries.
// The token is not verified: these values are hints the issuer put there for
// the client to echo back in headers, not authorisation decisions.
func IDTokenAccount(idToken string) (accountID, plan string) {
	// ===============================
	// opening the token to get at what the issuer wrote for us
	claims, err := jwtClaims(idToken)

	// ===============================
	// an opaque or malformed token simply carries no hints; callers treat the
	// empty strings as "not stated" and carry on
	if err != nil {
		return "", ""
	}

	// ===============================
	// the namespaced claim is where OpenAI puts what the backend expects to
	// see echoed back on each request
	return claimString(claims, "https://api.openai.com/auth", "chatgpt_account_id"),
		claimString(claims, "https://api.openai.com/auth", "chatgpt_plan_type")
}

// =============================================================================
//  jwtClaims - the payload of a JWT, decoded but deliberately not verified
// =============================================================================

// jwtClaims decodes the payload of a JWT without verifying it. We only use
// this to read non-security-critical hints the issuer put there for us, such
// as which account a ChatGPT token belongs to.
func jwtClaims(token string) (map[string]any, error) {
	// ================================================
	// header.payload.signature is the shape we need; anything shorter is an
	// opaque token and has no claims to read
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return nil, errors.New("not a JWT")
	}

	// ===============================
	// JWTs are base64url with the padding stripped, which is exactly what the
	// raw encoding expects
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, err
	}

	// ================================================
	// claims are decoded loosely because issuers add fields over time and we
	// only ever reach for the two or three we know about
	var claims map[string]any
	if err := json.Unmarshal(raw, &claims); err != nil {
		return nil, err
	}
	return claims, nil
}

// =============================================================================
//  claimString - a nested claim as text, empty when the issuer omitted it
// =============================================================================

func claimString(claims map[string]any, path ...string) string {
	// ===============================
	// walking down from the whole claim set, one path segment at a time
	var cur any = claims
	for _, key := range path {
		// ===============================
		// the issuer nests claims under a namespace, so a missing or
		// differently shaped level means the hint is simply not there
		m, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		cur = m[key]
	}

	// ===============================
	// a claim of the wrong type is treated the same as an absent one, since
	// every caller wants text or nothing
	s, _ := cur.(string)
	return s
}
