// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : cmd/subc/login.go
// Purpose       : The login subcommand, which signs in to one subscription
// =============================================================================

package main

import (
	// ===============================
	// standard library
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	// ===============================
	// own packages
	"github.com/idrak/subc/internal/oauth"
	"github.com/idrak/subc/internal/provider"
)

// =============================================================================
//  cmdLogin - runs a provider's OAuth flow and stores the credential it yields
// =============================================================================

func cmdLogin(args []string) error {
	// ================================================
	// flag phase: two ways out of the browser-and-callback happy path, for a
	// headless box and for a browser that cannot reach a local callback
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	var manual, noBrowser *bool
	cfg, _, err := loadConfig(fs, args, func(fs *flag.FlagSet) {
		manual = fs.Bool("manual", false, "paste the code back by hand instead of using a local callback")
		noBrowser = fs.Bool("no-browser", false, "print the URL instead of opening a browser")
	})
	if err != nil {
		return err
	}

	// ===============================
	// the registry is what knows which providers exist and how each signs in
	reg, err := buildQuiet(cfg)
	if err != nil {
		return err
	}

	// ================================================
	// target phase: work out which provider is being signed in to, and that it
	// is one that can be signed in to at all
	// ===============================
	// no name given: the useful answer is the list of names that would work
	name := fs.Arg(0)
	if name == "" {
		return fmt.Errorf("which provider? %s\n\n  subc login codex", signInNames(reg))
	}

	// ===============================
	// a name that is not configured is usually a typo, so the configured names
	// are shown next to it
	p, ok := reg.Get(name)
	if !ok {
		return fmt.Errorf("no provider named %q; configured: %s", name, allNames(reg))
	}
	// ===============================
	// a mock or a subprocess provider has no notion of an account
	auth, ok := p.(provider.Authenticator)
	if !ok {
		return fmt.Errorf("provider %q does not support signing in", name)
	}
	// ===============================
	// a nil descriptor means the provider is already keyed from the config, so
	// signing in would overwrite a working setup with a second one
	desc := auth.AuthDescriptor()
	if desc == nil {
		return fmt.Errorf("%s is configured with an API key, so there is nothing to sign in to", name)
	}

	// ================================================
	// browser phase: start the flow, then get the user in front of the
	// provider's own sign-in page
	// ===============================
	// the session holds the PKCE secret and, unless manual, the local callback
	// listener — both must be released whichever way this returns
	sess, err := oauth.Start(desc, *manual)
	if err != nil {
		return err
	}
	defer sess.Close()

	// ===============================
	// some providers need the user to know something before they click, such
	// as which account to pick
	if desc.Hint != "" {
		fmt.Printf("%s\n\n", desc.Hint)
	}
	// ===============================
	// the URL is always printed, even when a browser is opened, because that
	// is the only recovery if the wrong browser takes it
	fmt.Printf("Open this URL to sign in:\n\n  %s\n\n", sess.AuthURL)
	// ===============================
	// opening a browser is a convenience, and failing to open one is not a
	// failure of the sign-in
	if !*noBrowser && !*manual {
		if err := oauth.OpenBrowser(sess.AuthURL); err != nil {
			fmt.Printf("(could not open a browser automatically — open the URL above)\n\n")
		}
	}

	// ===============================
	// ten minutes is a person's pace: reading a hint, picking an account,
	// possibly a second factor
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	// ================================================
	// completion phase: the code comes back either through the terminal or
	// through the local callback, and either way it is exchanged and stored
	if *manual {
		// ===============================
		// the pasted line carries a trailing newline, and often a stray space
		// from the copy
		fmt.Print("Paste the code shown by the provider: ")
		line, rerr := bufio.NewReader(os.Stdin).ReadString('\n')
		if rerr != nil {
			return fmt.Errorf("reading the pasted code: %w", rerr)
		}
		t, err := sess.Complete(ctx, strings.TrimSpace(line))
		if err != nil {
			return err
		}
		// ===============================
		// the sign-in worked but the token is only in memory, so say exactly
		// that rather than letting the user believe they are signed in
		if err := auth.SaveToken(t); err != nil {
			return fmt.Errorf("signed in, but the credential could not be saved: %w", err)
		}
	} else {
		// ===============================
		// the redirect address is printed because a firewall prompt or a busy
		// port is the usual reason this wait never ends
		fmt.Printf("Waiting for the browser to finish (listening on %s)...\n", desc.Redirect)
		t, err := sess.Wait(ctx, 10*time.Minute)
		if err != nil {
			return err
		}
		if err := auth.SaveToken(t); err != nil {
			return fmt.Errorf("signed in, but the credential could not be saved: %w", err)
		}
	}

	// ================================================
	// confirmation phase: the plan tells the user which entitlement they just
	// connected, and the path tells them what to delete if they change machine
	st := provider.Status(p)
	plan := ""
	if st.Plan != "" {
		plan = " (plan: " + st.Plan + ")"
	}
	fmt.Printf("\nSigned in to %s%s.\n", desc.DisplayName, plan)
	fmt.Printf("Credential saved to %s\n", credentialsPathFor(cfg))
	return nil
}
