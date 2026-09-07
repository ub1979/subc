// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/oauth/callback_page.go
// Purpose       : The page the browser lands on when the sign-in comes back
// =============================================================================

package oauth

import (
	// ===============================
	// standard library
	"fmt"
	"net/http"
)

// =============================================================================
//  callbackPage - the only thing the user sees of this server in a browser
// =============================================================================

// ===============================
// self-contained on purpose: the browser reaches a one-shot listener that is
// about to shut down, so there is nothing left to serve a stylesheet from
const callbackPage = `<!doctype html>
<html><head><meta charset="utf-8"><title>%s</title>
<style>
 :root{color-scheme:light dark}
 body{font:16px/1.6 ui-sans-serif,system-ui,-apple-system,sans-serif;
      display:grid;place-items:center;min-height:100vh;margin:0;
      background:#fafaf9;color:#1c1917}
 @media (prefers-color-scheme:dark){body{background:#1c1917;color:#e7e5e4}}
 .card{max-width:32rem;padding:2rem;text-align:center}
 h1{font-size:1.25rem;margin:0 0 .5rem}
 p{margin:0;opacity:.75}
</style></head>
<body><div class="card"><h1>%s</h1><p>%s</p></div></body></html>
`

// =============================================================================
//  writePage - tells the user in the browser how the sign-in ended
// =============================================================================

func writePage(w http.ResponseWriter, status int, title, message string) {
	// ===============================
	// the body is HTML, and without the declared charset a provider's error
	// text comes back mangled in some browsers
	w.Header().Set("Content-Type", "text/html; charset=utf-8")

	// ===============================
	// the status carries the outcome for anything reading it as a machine,
	// while the body carries it for the person
	w.WriteHeader(status)

	// ===============================
	// title fills both the tab and the heading, so the browser tab alone says
	// whether the sign-in worked
	fmt.Fprintf(w, callbackPage, title, title, message)
}
