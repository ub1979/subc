package oauth

import (
	"os/exec"
	"runtime"
)

// OpenBrowser tries to open a URL in the user's default browser. Failure is
// not an error the caller should stop for: the URL is always printed as well,
// and on a headless machine there is nothing to open.
func OpenBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("/usr/bin/open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}
