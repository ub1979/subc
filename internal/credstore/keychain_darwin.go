//go:build darwin

// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/credstore/keychain_darwin.go
// Purpose       : Reading and writing Keychain items through /usr/bin/security
// =============================================================================

package credstore

import (
	// ===============================
	// standard library
	"bytes"
	"os/exec"
	"strings"
)

// =============================================================================
//  keychainGet - the stored secret for a service, ErrNotFound if there is none
// =============================================================================

// keychainGet shells out to /usr/bin/security rather than linking the
// Security framework, which keeps the build cgo-free and cross-compilable.
// The first read may prompt the user to allow access; that prompt is the
// user's own Keychain ACL doing its job and should not be worked around.
func keychainGet(service string) (string, error) {
	// ===============================
	// -w prints the password alone, so the secret is the whole of stdout
	cmd := exec.Command("/usr/bin/security", "find-generic-password", "-s", service, "-w")

	// ===============================
	// stderr is captured separately because it is the only place the tool
	// says why it failed
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb

	// ================================================
	// the tool exits non-zero both for "no such item" and for a real refusal,
	// so the message is what separates a missing login from a broken one
	if err := cmd.Run(); err != nil {
		if strings.Contains(errb.String(), "could not be found") {
			return "", ErrNotFound
		}
		return "", err
	}

	// ===============================
	// the tool adds a trailing newline that is not part of the secret
	return strings.TrimSpace(out.String()), nil
}

// =============================================================================
//  keychainSet - stores a refreshed secret back under the same service name
// =============================================================================

func keychainSet(service, value string) error {
	// -U updates in place if the item exists, preserving its ACL.
	cmd := exec.Command("/usr/bin/security", "add-generic-password",
		"-U", "-s", service, "-a", currentAccount(), "-w", value)

	// ===============================
	// stderr is drained so the tool never blocks on a full pipe, even though
	// only the exit status is reported upwards
	var errb bytes.Buffer
	cmd.Stderr = &errb
	return cmd.Run()
}

// =============================================================================
//  currentAccount - the account name a Keychain item is filed under
// =============================================================================

func currentAccount() string {
	// ===============================
	// the Keychain files items by account, and the vendor CLI uses the login
	// name, so we have to match it or we create a second item
	out, err := exec.Command("/usr/bin/id", "-un").Output()

	// ===============================
	// an empty account still updates the item that matches on service alone,
	// which is better than refusing to write the refreshed credential
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
