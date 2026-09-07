// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/oauth/exchange.go
// Purpose       : Trading an authorization code for the provider's token
// =============================================================================

package oauth

import (
	// ===============================
	// standard library
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/credstore"
)

// =============================================================================
//  Session.exchange - turns the one-time code into a token we can store
// =============================================================================

// exchange trades the authorization code for tokens.
func (s *Session) exchange(ctx context.Context, code, redirect string) (credstore.Token, error) {
	// ===============================
	// an authorization code is short-lived, so a request that hangs is
	// already a failed sign-in; better to say so than to wait on the caller's
	// deadline
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	// ===============================
	// this is the only place the verifier leaves the process: presenting it
	// against the challenge already in the authorization request is what
	// proves the exchange comes from the process that started the flow
	fields := map[string]string{
		"grant_type":    "authorization_code",
		"client_id":     s.Desc.ClientID,
		"code":          code,
		"redirect_uri":  redirect,
		"code_verifier": s.pkce.Verifier,
		"state":         s.state,
	}

	// ===============================
	// These token endpoints are not all documented, and they do not agree on
	// the request encoding. Try the declared one, then the other if the server
	// rejects the format outright, rather than failing a sign-in over it.
	encodings := []bool{s.Desc.FormEncoded, !s.Desc.FormEncoded}

	// ================================================
	// posting the exchange, at most once per encoding
	var raw []byte
	var lastStatus int
	for i, form := range encodings {
		// ===============================
		// a transport failure is not a format problem, so retrying in the
		// other encoding would only repeat it
		status, body, err := postToken(ctx, s.Desc.TokenURL, fields, form)
		if err != nil {
			return credstore.Token{}, fmt.Errorf("contacting %s: %w", s.Desc.TokenURL, err)
		}

		// ===============================
		// the first encoding the endpoint accepts is the answer
		if status == http.StatusOK {
			raw = body
			break
		}

		// ===============================
		// kept so a failure on the last attempt can be reported with the
		// provider's own words rather than a bare status
		lastStatus, raw = status, body

		// ===============================
		// Only a format-level rejection is worth retrying; a rejected code or
		// verifier will fail identically in the other encoding.
		retryable := status == http.StatusUnsupportedMediaType || status == http.StatusBadRequest
		if i == len(encodings)-1 || !retryable {
			return credstore.Token{}, fmt.Errorf("token exchange with %s failed (%d): %s",
				s.Desc.DisplayName, status, condense(body))
		}
	}

	// ===============================
	// belt and braces: no body means no token, and parsing nil would report
	// the wrong cause
	if raw == nil {
		return credstore.Token{}, fmt.Errorf("token exchange with %s failed (%d)", s.Desc.DisplayName, lastStatus)
	}

	// ================================================
	// reading the response in whichever shape this provider uses
	// ===============================
	// most providers answer in the conventional shape, so a descriptor only
	// supplies a parser when it differs
	parse := s.Desc.ParseToken
	if parse == nil {
		parse = ParseStandardToken
	}
	tok, err := parse(raw)
	if err != nil {
		return credstore.Token{}, err
	}

	// ===============================
	// a 200 with no access token would otherwise be stored as a working
	// credential and fail on the first real request instead
	if tok.AccessToken == "" {
		return credstore.Token{}, fmt.Errorf("%s returned no access token", s.Desc.DisplayName)
	}
	return tok, nil
}

// =============================================================================
//  postToken - one attempt at the token endpoint, in one encoding
// =============================================================================

// postToken performs one token-endpoint request in the given encoding and
// returns the status and body, leaving the interpretation to the caller.
func postToken(ctx context.Context, endpoint string, fields map[string]string, formEncoded bool) (int, []byte, error) {
	var (
		req *http.Request
		err error
	)

	// ================================================
	// the two encodings the vendors between them accept
	if formEncoded {
		// ===============================
		// the classic OAuth encoding, which the older endpoints require
		form := url.Values{}
		for k, v := range fields {
			form.Set(k, v)
		}
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
		if err == nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
	} else {
		// ===============================
		// the newer endpoints take the same fields as a JSON object; a
		// marshal failure here is a programming fault, not a server one
		body, merr := json.Marshal(fields)
		if merr != nil {
			return 0, nil, merr
		}
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(string(body)))
		if err == nil {
			req.Header.Set("Content-Type", "application/json")
		}
	}

	// ===============================
	// either branch may have failed to build the request, and both land here
	if err != nil {
		return 0, nil, err
	}

	// ===============================
	// some endpoints answer HTML unless the caller insists on JSON
	req.Header.Set("Accept", "application/json")

	// ===============================
	// the context carries the deadline, so no client-level timeout is needed
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()

	// ===============================
	// a token response is small; the limit keeps a misbehaving or wrong
	// endpoint from reading a page of HTML into memory
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, raw, nil
}

// =============================================================================
//  ParseStandardToken - reads the token shape most providers return
// =============================================================================

// ParseStandardToken reads a conventional OAuth token response.
func ParseStandardToken(raw []byte) (credstore.Token, error) {
	// ===============================
	// only the fields this server stores are named; anything else the
	// provider sends is deliberately ignored
	var out struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		IDToken      string `json:"id_token"`
		ExpiresIn    int    `json:"expires_in"`
		Scope        string `json:"scope"`
	}

	// ===============================
	// a body that will not decode means the endpoint is not the one we think
	// it is, which the caller cannot recover from silently
	if err := json.Unmarshal(raw, &out); err != nil {
		return credstore.Token{}, fmt.Errorf("could not parse the token response: %w", err)
	}
	tok := credstore.Token{
		AccessToken:  out.AccessToken,
		RefreshToken: out.RefreshToken,
		IDToken:      out.IDToken,
	}

	// ===============================
	// the wire carries a lifetime, but the store needs an instant; leaving it
	// zero when the provider says nothing marks the token as never expiring
	// on its own
	if out.ExpiresIn > 0 {
		tok.Expires = time.Now().Add(time.Duration(out.ExpiresIn) * time.Second)
	}

	// ===============================
	// the granted scopes can differ from the ones asked for, and it is the
	// grant that decides what this token may do
	if out.Scope != "" {
		tok.Scopes = strings.Fields(out.Scope)
	}
	return tok, nil
}

// =============================================================================
//  condense - makes a provider's error body fit on a terminal line
// =============================================================================

func condense(raw []byte) string {
	// ===============================
	// error bodies arrive pretty-printed, and a multi-line blob buried in an
	// error message is harder to read than a single line
	s := strings.TrimSpace(string(raw))
	s = strings.ReplaceAll(s, "\n", " ")

	// ===============================
	// the useful part of these bodies is at the front; the rest is stack or
	// markup the user cannot act on
	if len(s) > 300 {
		s = s[:297] + "..."
	}
	return s
}
