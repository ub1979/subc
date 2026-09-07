//go:build darwin

package credstore

import (
	"bytes"
	"os/exec"
	"strings"
)

// keychainGet shells out to /usr/bin/security rather than linking the
// Security framework, which keeps the build cgo-free and cross-compilable.
// The first read may prompt the user to allow access; that prompt is the
// user's own Keychain ACL doing its job and should not be worked around.
func keychainGet(service string) (string, error) {
	cmd := exec.Command("/usr/bin/security", "find-generic-password", "-s", service, "-w")
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		if strings.Contains(errb.String(), "could not be found") {
			return "", ErrNotFound
		}
		return "", err
	}
	return strings.TrimSpace(out.String()), nil
}

func keychainSet(service, value string) error {
	// -U updates in place if the item exists, preserving its ACL.
	cmd := exec.Command("/usr/bin/security", "add-generic-password",
		"-U", "-s", service, "-a", currentAccount(), "-w", value)
	var errb bytes.Buffer
	cmd.Stderr = &errb
	return cmd.Run()
}

func currentAccount() string {
	out, err := exec.Command("/usr/bin/id", "-un").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
