// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : cmd/subc/doctor.go
// Purpose       : The doctor subcommand, which probes every provider
// =============================================================================

package main

import (
	// ===============================
	// standard library
	"context"
	"flag"
	"fmt"
	"os"
	"text/tabwriter"
	"time"
)

// =============================================================================
//  cmdDoctor - reports whether each configured provider could serve right now
// =============================================================================

func cmdDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	cfg, path, err := loadConfig(fs, args, nil)
	if err != nil {
		return err
	}

	// ===============================
	// no start-up chatter here: this command's own table is the output
	reg, err := buildQuiet(cfg)
	if err != nil {
		return err
	}

	// ================================================
	// context phase: naming the config and the address first, because a
	// surprising answer below is most often a config the user forgot about
	fmt.Printf("config: %s\n", path)
	if _, statErr := os.Stat(path); statErr != nil {
		fmt.Printf("        (not present; using defaults)\n")
	}
	fmt.Printf("listen: %s\n\n", cfg.Listen)

	// ===============================
	// generous, because every provider is probed in turn and each may have to
	// refresh a token over the network
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// ================================================
	// probe phase: one row per provider, aligned so the states line up
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "PROVIDER\tSTATUS\tDETAIL")
	failures := 0
	for _, p := range reg.Providers() {
		// ===============================
		// the reason is folded onto one line, since the table is what makes
		// several providers comparable at a glance
		if err := p.Health(ctx); err != nil {
			failures++
			fmt.Fprintf(w, "%s\tnot ready\t%s\n", p.Name(), oneLine(err.Error()))
			continue
		}
		// ===============================
		// a model count proves the provider answered rather than merely
		// holding a credential; a listing failure is not fatal to the check
		models, _ := p.Models(ctx)
		fmt.Fprintf(w, "%s\tready\t%d model(s)\n", p.Name(), len(models))
	}
	w.Flush()

	// ================================================
	// remedy phase: "not ready" almost always means "not signed in yet", so
	// the exact commands that fix it follow the table
	if failures > 0 {
		fmt.Printf("\n%d provider(s) not ready — sign in and they will be:\n", failures)
		fmt.Printf("  subc login codex     for the ChatGPT subscription\n")
		fmt.Printf("  subc login claude    for the Claude subscription\n")
		fmt.Printf("\nOr start the server and open http://%s/auth in a browser.\n", cfg.Listen)
	}
	return nil
}
