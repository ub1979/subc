// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/codex/auth.go
// Purpose       : Exchanges a stored refresh token for a fresh ChatGPT session
// =============================================================================

package codex

import (
	// ===============================
	// standard library
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/credstore"
)

// =============================================================================
//  oauth constants - the Codex CLI's public client registration
// =============================================================================

// These constants are the public client identifiers the Codex CLI itself
// presents. They are not secrets — they identify the *application*, while the
// user's own refresh token is what identifies and authorises the user.
const (
	// ===============================
	// the token endpoint, shared with the interactive sign-in in login.go so
	// both routes mint credentials the same way
	oauthTokenURL = "https://auth.openai.com/oauth/token"

	// ===============================
	// the application id OpenAI registered for the CLI; a refresh presented
	// under any other client id is rejected
	oauthClientID = "app_EMoamEEZ73f0CkXaXp7hrann"

	// ===============================
	// the scopes a refresh must ask for again, since the grant is re-issued
	// rather than merely extended
	oauthScope = "openid profile email"
)

// =============================================================================
//  refreshResponse - the token endpoint's reply, success or failure
// =============================================================================

// Both outcomes are decoded into one struct because the endpoint answers a
// failure with a 200 body often enough that the status alone is not
// trustworthy.
type refreshResponse struct {
	// ================================================
	// the short-lived credential every request is signed with
	AccessToken string `json:"access_token"`

	// ================================================
	// may be rotated on each refresh, so the new one has to be stored or the
	// next refresh will fail
	RefreshToken string `json:"refresh_token"`

	// ================================================
	// carries the account id and plan claims this adapter has to echo back to
	// the ChatGPT backend
	IDToken string `json:"id_token"`

	// ================================================
	// lifetime in seconds, turned into an absolute time below so the store can
	// decide when to refresh again
	ExpiresIn int `json:"expires_in"`

	// ================================================
	// always "Bearer" in practice; read only so a change would be visible
	TokenType string `json:"token_type"`

	// ================================================
	// the OAuth error pair, present only on a rejection
	Error     string `json:"error"`
	ErrorDesc string `json:"error_description"`
}

// =============================================================================
//  newRefresher - the credential store's hook for renewing a ChatGPT token
// =============================================================================

// newRefresher returns the Refresher for ChatGPT subscription credentials.
func newRefresher(hc *http.Client) credstore.Refresher {
	// ===============================
	// the adapter's own client is captured so a proxy, or a test transport,
	// applies to refreshes as well as to chat traffic
	return func(ctx context.Context, refreshToken string) (credstore.Token, error) {
		// ================================================
		// ask for a new token
		// ================================================

		// ===============================
		// OpenAI's token endpoint takes JSON here rather than the usual form
		// encoding, which is one of the places this flow is not standard
		body, err := json.Marshal(map[string]string{
			"client_id":     oauthClientID,
			"grant_type":    "refresh_token",
			"refresh_token": refreshToken,
			"scope":         oauthScope,
		})
		if err != nil {
			return credstore.Token{}, err
		}

		// ===============================
		// a bounded deadline of its own: a refresh sits in front of a user's
		// request, so it must not inherit a streaming turn's patience
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, oauthTokenURL, bytes.NewReader(body))
		if err != nil {
			return credstore.Token{}, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")

		resp, err := hc.Do(req)
		if err != nil {
			return credstore.Token{}, err
		}
		defer resp.Body.Close()

		// ================================================
		// read the reply
		// ================================================

		// ===============================
		// the body is read whole but bounded, because the error text is needed
		// for the message below and an unbounded read trusts the far end
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		var out refreshResponse
		_ = json.Unmarshal(raw, &out)

		// ===============================
		// a missing access token counts as a failure even on a 200, since the
		// endpoint has been seen answering that way
		if resp.StatusCode != http.StatusOK || out.AccessToken == "" {
			msg := out.ErrorDesc
			if msg == "" {
				msg = out.Error
			}
			if msg == "" {
				msg = string(bytes.TrimSpace(raw))
			}

			// ===============================
			// A rejected refresh token cannot be recovered from here; the user
			// has to log in with the CLI again.
			return credstore.Token{}, fmt.Errorf("oauth refresh failed (%d): %s", resp.StatusCode, msg)
		}

		// ================================================
		// hand back the renewed credential
		// ================================================

		// ===============================
		// the refresh token is carried through because OpenAI may rotate it,
		// and the id token because the account id lives in its claims
		tok := credstore.Token{
			AccessToken:  out.AccessToken,
			RefreshToken: out.RefreshToken,
			IDToken:      out.IDToken,
		}

		// ===============================
		// an absolute expiry is what the store compares against; leaving it
		// zero when the endpoint said nothing means "refresh on first failure"
		if out.ExpiresIn > 0 {
			tok.Expires = time.Now().Add(time.Duration(out.ExpiresIn) * time.Second)
		}
		return tok, nil
	}
}
