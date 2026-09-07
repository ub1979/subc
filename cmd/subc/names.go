// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : cmd/subc/names.go
// Purpose       : The provider-name lists the sign-in errors quote back
// =============================================================================

package main

import (
	// ===============================
	// standard library
	"strings"

	// ===============================
	// own packages
	"github.com/idrak/subc/internal/provider"
)

// =============================================================================
//  signInNames - the providers a `subc login` could actually name
// =============================================================================

func signInNames(reg *provider.Registry) string {
	// ===============================
	// only a provider with a descriptor has a sign-in flow; the rest would be
	// dead ends if they were offered here
	var names []string
	for _, p := range reg.Providers() {
		if a, ok := p.(provider.Authenticator); ok && a.AuthDescriptor() != nil {
			names = append(names, p.Name())
		}
	}
	// ===============================
	// an empty list is a configuration answer rather than an empty line: every
	// provider is keyed, mocked, or a subprocess
	if len(names) == 0 {
		return "(no configured provider supports signing in)"
	}
	return strings.Join(names, ", ")
}

// =============================================================================
//  allNames - every configured provider, for a "no such provider" message
// =============================================================================

func allNames(reg *provider.Registry) string {
	// ===============================
	// the full list is what turns a typo into an obvious correction
	var names []string
	for _, p := range reg.Providers() {
		names = append(names, p.Name())
	}
	return strings.Join(names, ", ")
}
