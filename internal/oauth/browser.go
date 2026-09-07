// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/oauth/browser.go
// Purpose       : Opens the user's default browser at the authorization URL
// =============================================================================

package oauth

import (
	// ===============================
	// standard library
	"os/exec"
	"runtime"
)

// =============================================================================
//  OpenBrowser - a best-effort attempt to put the sign-in page in front of
//  the user
// =============================================================================

// OpenBrowser tries to open a URL in the user's default browser. Failure is
// not an error the caller should stop for: the URL is always printed as well,
// and on a headless machine there is nothing to open.
func OpenBrowser(url string) error {
	// ================================================
	// there is no portable way to do this, so each platform gets the launcher
	// it actually ships with
	var cmd *exec.Cmd
	switch runtime.GOOS {
	// ===============================
	// the absolute path avoids picking up anything else called "open" that
	// happens to be earlier on PATH
	case "darwin":
		cmd = exec.Command("/usr/bin/open", url)

	// ===============================
	// the shell handler is what Windows uses for a URL with no application
	// bound to it directly
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)

	// ===============================
	// the freedesktop launcher covers the Unix desktops; where it is missing
	// the caller falls back to printing the URL
	default:
		cmd = exec.Command("xdg-open", url)
	}

	// ===============================
	// Start rather than Run: the browser outlives this process, and waiting
	// on it would hang the sign-in
	return cmd.Start()
}
