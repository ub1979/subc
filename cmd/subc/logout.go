// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : cmd/subc/logout.go
// Purpose       : The logout subcommand, which drops subc's own credential
// =============================================================================

package main

import (
	// ===============================
	// standard library
	"flag"
	"fmt"

	// ===============================
	// own packages
	"github.com/idrak/subc/internal/provider"
)

// =============================================================================
//  cmdLogout - forgets the credential subc obtained for one provider
// =============================================================================

func cmdLogout(args []string) error {
	fs := flag.NewFlagSet("logout", flag.ContinueOnError)
	cfg, _, err := loadConfig(fs, args, nil)
	if err != nil {
		return err
	}
	reg, err := buildQuiet(cfg)
	if err != nil {
		return err
	}

	// ================================================
	// target phase: signing out of the wrong provider is silent damage, so
	// the name is never guessed
	name := fs.Arg(0)
	if name == "" {
		return fmt.Errorf("which provider? %s", signInNames(reg))
	}
	p, ok := reg.Get(name)
	if !ok {
		return fmt.Errorf("no provider named %q; configured: %s", name, allNames(reg))
	}
	// ===============================
	// a provider keyed from the config has nothing of ours to remove; the key
	// is the user's to delete from the file
	auth, ok := p.(provider.Authenticator)
	if !ok {
		return fmt.Errorf("provider %q has no credential to remove", name)
	}
	if err := auth.Forget(); err != nil {
		return err
	}

	// ================================================
	// subc only ever removes what subc stored, and saying so heads off the
	// fear that this just signed the user out of their vendor CLI as well
	fmt.Printf("Removed subc's credential for %s.\n", name)
	fmt.Printf("Any login the vendor CLI made on this machine was left untouched.\n")
	return nil
}
