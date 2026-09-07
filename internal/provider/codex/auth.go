package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/idrak/subc/internal/credstore"
)

// These constants are the public client identifiers the Codex CLI itself
// presents. They are not secrets — they identify the *application*, while the
// user's own refresh token is what identifies and authorises the user.
const (
	oauthTokenURL = "https://auth.openai.com/oauth/token"
	oauthClientID = "app_EMoamEEZ73f0CkXaXp7hrann"
	oauthScope    = "openid profile email"
)

type refreshResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	ExpiresIn    int    `json:"expires_in"`
	TokenType    string `json:"token_type"`
	Error        string `json:"error"`
	ErrorDesc    string `json:"error_description"`
}

// newRefresher returns the Refresher for ChatGPT subscription credentials.
func newRefresher(hc *http.Client) credstore.Refresher {
	return func(ctx context.Context, refreshToken string) (credstore.Token, error) {
		body, err := json.Marshal(map[string]string{
			"client_id":     oauthClientID,
			"grant_type":    "refresh_token",
			"refresh_token": refreshToken,
			"scope":         oauthScope,
		})
		if err != nil {
			return credstore.Token{}, err
		}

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

		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		var out refreshResponse
		_ = json.Unmarshal(raw, &out)

		if resp.StatusCode != http.StatusOK || out.AccessToken == "" {
			msg := out.ErrorDesc
			if msg == "" {
				msg = out.Error
			}
			if msg == "" {
				msg = string(bytes.TrimSpace(raw))
			}
			// A rejected refresh token cannot be recovered from here; the user
			// has to log in with the CLI again.
			return credstore.Token{}, fmt.Errorf("oauth refresh failed (%d): %s", resp.StatusCode, msg)
		}

		tok := credstore.Token{
			AccessToken:  out.AccessToken,
			RefreshToken: out.RefreshToken,
			IDToken:      out.IDToken,
		}
		if out.ExpiresIn > 0 {
			tok.Expires = time.Now().Add(time.Duration(out.ExpiresIn) * time.Second)
		}
		return tok, nil
	}
}
