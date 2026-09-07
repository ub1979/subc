// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/anthropic/auth.go
// Purpose       : Exchanging a Claude refresh token for a fresh access token
// =============================================================================

package anthropic

import (
	// ===============================
	// standard library
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/credstore"
)

// =============================================================================
//  newRefresher - the refresh hook the credential store calls on expiry
// =============================================================================

// newRefresher exchanges the Claude Code refresh token for a new access token.
func newRefresher(hc *http.Client) credstore.Refresher {
	// ===============================
	// the client is captured rather than passed per call, so refreshes reuse
	// the same pooled connections as inference does
	return func(ctx context.Context, refreshToken string) (credstore.Token, error) {
		// ================================================
		// ask for a new token
		// ================================================

		// ===============================
		// the refresh grant carries no secret beyond the token itself; the
		// client id identifies which registration the token belongs to
		body, _ := json.Marshal(map[string]string{
			"grant_type":    "refresh_token",
			"refresh_token": refreshToken,
			"client_id":     oauthClientID,
		})

		// ===============================
		// a refresh sits in front of a waiting request, so it is bounded well
		// below any inference deadline rather than inheriting one
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()

		// ===============================
		// the token endpoint takes JSON here, not the form encoding that OAuth
		// servers more commonly expect
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, oauthTokenURL, bytes.NewReader(body))
		if err != nil {
			return credstore.Token{}, err
		}
		req.Header.Set("Content-Type", "application/json")

		// ===============================
		// a transport failure leaves the stored credential untouched, so the
		// caller can try again later
		resp, err := hc.Do(req)
		if err != nil {
			return credstore.Token{}, err
		}
		defer resp.Body.Close()

		// ================================================
		// read the reply
		// ================================================

		// ===============================
		// capped because this response is small in every legitimate case and
		// an intermediary's error page is not worth buffering in full
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

		// ===============================
		// both the success and the failure shapes are decoded at once, since
		// a non-200 still carries a usable explanation in the same body
		var out struct {
			AccessToken  string `json:"access_token"`
			RefreshToken string `json:"refresh_token"`
			ExpiresIn    int    `json:"expires_in"`
			Scope        string `json:"scope"`
			Error        string `json:"error"`
			ErrorDesc    string `json:"error_description"`
		}
		_ = json.Unmarshal(raw, &out)

		// ===============================
		// a 200 with no access token is as useless as an outright refusal, so
		// both are reported the same way, preferring the most specific text
		// the server offered
		if resp.StatusCode != http.StatusOK || out.AccessToken == "" {
			msg := out.ErrorDesc
			if msg == "" {
				msg = out.Error
			}
			if msg == "" {
				msg = strings.TrimSpace(string(raw))
			}
			return credstore.Token{}, fmt.Errorf("oauth refresh failed (%d): %s", resp.StatusCode, msg)
		}

		// ================================================
		// hand back the refreshed credential
		// ================================================

		// ===============================
		// the reply may rotate the refresh token, so whatever came back is
		// what gets stored
		tok := credstore.Token{AccessToken: out.AccessToken, RefreshToken: out.RefreshToken}

		// ===============================
		// a lifetime is turned into an absolute instant here, because the
		// store compares against the clock rather than counting down
		if out.ExpiresIn > 0 {
			tok.Expires = time.Now().Add(time.Duration(out.ExpiresIn) * time.Second)
		}

		// ===============================
		// scopes arrive space-separated on the wire but are stored as a list
		if out.Scope != "" {
			tok.Scopes = strings.Fields(out.Scope)
		}
		return tok, nil
	}
}
