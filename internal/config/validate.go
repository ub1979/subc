// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/config/validate.go
// Purpose       : Refusing a configuration that is unsafe or cannot be served
// =============================================================================

package config

import (
	// ===============================
	// standard library
	"fmt"
	"strings"
)

// =============================================================================
//  Config.Validate - the checks that must pass before the server may start
// =============================================================================

func (c *Config) Validate() error {
	// ================================================
	// address phase: an empty listen address is filled in, then judged
	// ===============================
	// a config that says nothing about the address still gets the documented
	// default rather than binding every interface on :0
	if c.Listen == "" {
		c.Listen = "127.0.0.1:11434"
	}
	// ===============================
	// exposing the port beyond this machine hands the user's subscription to
	// whoever can reach it, so an unkeyed public bind fails closed
	if !isLoopback(c.Listen) && c.APIKey == "" {
		return fmt.Errorf("listen address %q is not loopback, so api_key must be set: "+
			"without it, anyone who can reach this port can spend your subscription", c.Listen)
	}

	// ================================================
	// provider phase: every stanza must be routable and uniquely named
	// ===============================
	// routing is by name, so a name used twice would silently shadow one of
	// the two providers
	seen := map[string]bool{}
	for i, p := range c.Providers {
		// ===============================
		// without a type there is no adapter to build
		if p.Type == "" {
			return fmt.Errorf("providers[%d]: type is required", i)
		}
		// ===============================
		// an unnamed stanza borrows the adapter's own name
		name := p.Name
		if name == "" {
			name = defaultName(p.Type)
		}
		// ===============================
		// still nameless means the type is unknown, or is one that refuses to
		// pick a name for the user (subprocess)
		if name == "" {
			return fmt.Errorf("providers[%d]: unknown type %q", i, p.Type)
		}
		// ===============================
		// the collision is reported rather than resolved, since guessing which
		// stanza the user meant would route requests to the wrong upstream
		if seen[name] {
			return fmt.Errorf("providers[%d]: duplicate provider name %q", i, name)
		}
		seen[name] = true

		// ================================================
		// a subprocess provider is the one kind that cannot be discovered, so
		// it must be described in full
		if p.Type == "subprocess" {
			// ===============================
			// there is nothing to run without a command
			if p.Command == "" {
				return fmt.Errorf("providers[%d] (%s): command is required for a subprocess provider", i, name)
			}
			// ===============================
			// a CLI has no catalogue endpoint, so the config file is the only
			// place the served models can come from
			if len(p.Models) == 0 {
				return fmt.Errorf("providers[%d] (%s): models is required for a subprocess provider, "+
					"since a CLI cannot be asked what it serves", i, name)
			}
		}
	}
	return nil
}

// =============================================================================
//  isLoopback - whether a bind address keeps the server on this machine
// =============================================================================

func isLoopback(addr string) bool {
	// ===============================
	// the port is cut from the right, so an IPv6 address keeps its own colons
	host := addr
	if i := strings.LastIndex(addr, ":"); i >= 0 {
		host = addr[:i]
	}
	// ===============================
	// an IPv6 host arrives bracketed as [::1] and the brackets are not part of
	// the address
	host = strings.Trim(host, "[]")
	// ===============================
	// the spellings a user reaches for when they mean this machine; the empty
	// host is the port-only form such as ":11434"
	switch host {
	case "", "localhost", "127.0.0.1", "::1":
		return true
	}
	// ===============================
	// the whole 127.0.0.0/8 block is loopback, not just 127.0.0.1
	return strings.HasPrefix(host, "127.")
}
