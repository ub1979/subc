// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/openaiapi/models.go
// Purpose       : Serves the model catalogue over the OpenAI /v1/models routes
// =============================================================================

package openaiapi

import (
	// ===============================
	// standard library
	"net/http"
	"time"

	// ===============================
	// own packages
	"github.com/idrak/subc/internal/core"
)

// =============================================================================
//  Handler.listModels - the catalogue every provider between them offers
// =============================================================================

func (h *Handler) listModels(w http.ResponseWriter, r *http.Request) {
	// ===============================
	// a provider that cannot be reached fails the whole listing, because a
	// silently short catalogue looks to the client like a missing model
	models, err := h.Registry.AllModels(r.Context())
	if err != nil {
		writeError(w, core.AsError(err))
		return
	}

	// ===============================
	// two entries per model at most, since each is advertised under both its
	// bare and its prefixed name
	data := make([]map[string]any, 0, len(models)*2)

	// ===============================
	// two providers can offer the same bare name, and the catalogue must not
	// list it twice
	seen := map[string]bool{}

	// ===============================
	// one entry in the OpenAI model shape, skipping anything already listed
	add := func(id, owner string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		data = append(data, map[string]any{
			"id":       id,
			"object":   "model",
			"created":  time.Now().Unix(),
			"owned_by": owner,
		})
	}

	for _, m := range models {
		// Advertise both the bare name and the prefixed one, so a client can
		// disambiguate when two providers offer the same model name.
		add(m.ID, m.Provider)
		add(m.Provider+"/"+m.ID, m.Provider)
	}

	// ===============================
	// the list envelope the OpenAI SDKs expect around any collection
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
}

// =============================================================================
//  Handler.getModel - confirms one model exists and says who owns it
// =============================================================================

func (h *Handler) getModel(w http.ResponseWriter, r *http.Request) {
	// ===============================
	// resolving is the check: a name no provider claims comes back as the
	// registry's own not-found error
	id := r.PathValue("id")
	p, upstream, err := h.Registry.Resolve(r.Context(), id)
	if err != nil {
		writeError(w, core.AsError(err))
		return
	}

	// ===============================
	// the id echoes what was asked for, while root exposes the upstream name
	// it resolved to, which is what makes an alias diagnosable
	writeJSON(w, http.StatusOK, map[string]any{
		"id":       id,
		"object":   "model",
		"created":  time.Now().Unix(),
		"owned_by": p.Name(),
		"root":     upstream,
	})
}
