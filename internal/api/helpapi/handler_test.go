// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/helpapi/handler_test.go
// Purpose       : Exercises serving the help page
// =============================================================================

package helpapi

import (
	// ===============================
	// standard library
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHelpPageIsServedAsHTML(t *testing.T) {
	mux := http.NewServeMux()
	(&Handler{}).Register(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	for _, path := range []string{"/help", "/help/"} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()

		if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
			t.Fatalf("%s: %d %s", path, resp.StatusCode, resp.Header.Get("Content-Type"))
		}
		// ===============================
		// the page must ask the real endpoints rather than carry its own list
		for _, want := range []string{"/v1/models", "/v1/chat/completions", "/health", "Try it"} {
			if !strings.Contains(string(body), want) {
				t.Errorf("%s: page does not mention %q", path, want)
			}
		}
		// ===============================
		// nothing may be loaded from another origin, and nothing server-supplied
		// may be written as markup
		if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") {
			t.Errorf("CSP = %q", csp)
		}
		if strings.Contains(string(body), "innerHTML") {
			t.Error("page must use textContent, not innerHTML")
		}
	}
}
