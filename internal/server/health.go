// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/server/health.go
// Purpose       : The /health report on whether each provider can be used yet
// =============================================================================

package server

import (
	// ===============================
	// standard library
	"context"
	"encoding/json"
	"net/http"
	"time"

	// ===============================
	// own packages
	"github.com/idrak/subc/internal/provider"
)

// =============================================================================
//  health - answers /health with a per-provider readiness report
// =============================================================================

func health(w http.ResponseWriter, r *http.Request, reg *provider.Registry) {
	// ===============================
	// a health probe that hangs is worse than one that fails, and a provider
	// check may reach the network
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	// ================================================
	// survey phase: ask every provider whether it could serve a request now
	providers := []map[string]any{}
	healthy := 0
	for _, p := range reg.Providers() {
		// ===============================
		// the failure reason is reported alongside the provider, because "not
		// signed in" and "upstream is down" call for different actions
		entry := map[string]any{"name": p.Name(), "ok": true}
		if err := p.Health(ctx); err != nil {
			entry["ok"] = false
			entry["error"] = err.Error()
		} else {
			healthy++
		}
		providers = append(providers, entry)
	}

	// ================================================
	// The status describes the providers; the HTTP code describes the server.
	// Signing in happens *after* the server starts, so "nothing signed in yet"
	// is a normal state, not an outage — a start script probing this endpoint
	// must be able to tell "up but idle" from "failed to start".
	state := "ok"
	switch {
	case len(providers) == 0:
		state = "no_providers"
	case healthy == 0:
		state = "no_credentials"
	case healthy < len(providers):
		state = "degraded"
	}

	// ================================================
	// always 200 while the server is up; the body carries the real news
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status":    state,
		"ready":     healthy,
		"total":     len(providers),
		"providers": providers,
	})
}
