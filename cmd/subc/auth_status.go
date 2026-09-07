// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : cmd/subc/auth_status.go
// Purpose       : The auth subcommand, which shows where each provider stands
// =============================================================================

package main

import (
	// ===============================
	// standard library
	"flag"
	"fmt"
	"os"
	"text/tabwriter"

	// ===============================
	// own packages
	"github.com/idrak/subc/internal/provider"
)

// =============================================================================
//  cmdAuth - reports who is signed in, and what to run for who is not
// =============================================================================

func cmdAuth(args []string) error {
	fs := flag.NewFlagSet("auth", flag.ContinueOnError)
	cfg, _, err := loadConfig(fs, args, nil)
	if err != nil {
		return err
	}
	reg, err := buildQuiet(cfg)
	if err != nil {
		return err
	}

	// ===============================
	// the store's path is shown first, because "signed in" is only meaningful
	// once the user knows which file is being read
	fmt.Printf("credentials: %s\n\n", credentialsPathFor(cfg))

	// ================================================
	// table phase: one row per provider, and a note of every one that still
	// needs the user to do something
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "PROVIDER\tSTATE\tDETAIL")
	needLogin := []string{}
	for _, p := range reg.Providers() {
		st := provider.Status(p)
		switch {
		// ===============================
		// the plan is the most useful detail when there is one; otherwise
		// where the credential came from is the next best thing to know
		case st.SignedIn:
			detail := st.Plan
			if detail == "" {
				detail = st.Source
			}
			// ===============================
			// an expiry that is close explains a sign-in that is about to
			// start failing
			if st.Expires != "" {
				detail += "  expires " + st.Expires
			}
			fmt.Fprintf(w, "%s\tsigned in\t%s\n", st.Provider, detail)
		// ===============================
		// a broken credential is not the same as a missing one, and it is not
		// fixed by signing in again blindly
		case st.Error != "":
			fmt.Fprintf(w, "%s\tproblem\t%s\n", st.Provider, oneLine(st.Error))
		// ===============================
		// the row carries the exact command, so the fix can be copied straight
		// out of the table
		case st.CanSignIn:
			needLogin = append(needLogin, st.Provider)
			fmt.Fprintf(w, "%s\tnot signed in\trun: subc login %s\n", st.Provider, st.Provider)
		// ===============================
		// a provider keyed from the config is ready without any sign-in at all
		default:
			fmt.Fprintf(w, "%s\tready\tno sign-in needed\n", st.Provider)
		}
	}
	w.Flush()

	// ================================================
	// the browser route is offered because a remote or headless shell is
	// exactly where `subc login` is hardest to complete
	if len(needLogin) > 0 {
		fmt.Printf("\nSign in from a browser instead: start the server and open http://%s/auth\n", cfg.Listen)
	}
	return nil
}
