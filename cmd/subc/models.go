// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : cmd/subc/models.go
// Purpose       : The models subcommand, which lists everything servable
// =============================================================================

package main

import (
	// ===============================
	// standard library
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"
)

// =============================================================================
//  cmdModels - prints every model the configured providers can serve
// =============================================================================

func cmdModels(args []string) error {
	fs := flag.NewFlagSet("models", flag.ContinueOnError)
	var asJSON *bool
	cfg, _, err := loadConfig(fs, args, func(fs *flag.FlagSet) {
		asJSON = fs.Bool("json", false, "print a JSON array instead of a table, for scripts")
	})
	if err != nil {
		return err
	}
	// ===============================
	// the table is the output, so the registry is built without its usual
	// start-up lines
	reg, err := buildQuiet(cfg)
	if err != nil {
		return err
	}

	// ===============================
	// listing may reach every upstream, so the whole walk is bounded
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	models, err := reg.AllModels(ctx)
	if err != nil {
		return err
	}

	// ================================================
	// table phase: the names printed here are exactly what a client sends back
	// as its "model", so they are shown provider-prefixed
	// ===============================
	// scripts want the names a client must send, which are the prefixed ones
	if asJSON != nil && *asJSON {
		type row struct {
			Name          string   `json:"name"`
			Provider      string   `json:"provider"`
			ContextLength int      `json:"context_length"`
			Capabilities  []string `json:"capabilities"`
		}
		rows := make([]row, 0, len(models))
		for _, m := range models {
			rows = append(rows, row{m.Provider + "/" + m.ID, m.Provider, m.ContextLen, m.Capabilities})
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(rows)
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "MODEL\tPROVIDER\tCONTEXT\tCAPABILITIES")
	for _, m := range models {
		// ===============================
		// a provider that advertises nothing still serves text, so an empty
		// list is shown as the capability it does have
		caps := strings.Join(m.Capabilities, ",")
		if caps == "" {
			caps = "text"
		}
		fmt.Fprintf(w, "%s/%s\t%s\t%d\t%s\n", m.Provider, m.ID, m.Provider, m.ContextLen, caps)
	}
	// ===============================
	// nothing is on screen until the writer flushes, so its error is the
	// command's error
	return w.Flush()
}
