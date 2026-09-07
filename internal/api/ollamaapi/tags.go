// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/ollamaapi/tags.go
// Purpose       : describes the available models to clients in the shape
//                 Ollama's discovery endpoints return
// =============================================================================

package ollamaapi

import (
	// ===============================
	// standard library
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/core"
)

// =============================================================================
//  tags - answers GET /api/tags, the list a model picker is built from
// =============================================================================

func (h *Handler) tags(w http.ResponseWriter, r *http.Request) {
	// ===============================
	// every configured subscription is asked, because a client expects one
	// flat list rather than a per-provider view
	models, err := h.Registry.AllModels(r.Context())
	if err != nil {
		writeError(w, core.AsError(err))
		return
	}

	// ================================================
	// each core model is restated in Ollama's own vocabulary, which is the
	// only shape the client's parser accepts
	out := make([]map[string]any, 0, len(models))
	for _, m := range models {
		out = append(out, tagEntry(m))
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": out})
}

// =============================================================================
//  tagEntry - one model rendered as the catalogue entry Ollama would return
// =============================================================================

func tagEntry(m core.Model) map[string]any {
	// ===============================
	// Ollama names carry a tag; clients display and re-send the full string.
	name := m.Provider + "/" + m.ID + ":latest"

	// ===============================
	// clients group the picker by family, and an empty one collapses the list
	// into a single unnamed group, so the provider stands in for it
	family := m.Family
	if family == "" {
		family = m.Provider
	}

	// ================================================
	// the fields with no remote counterpart are filled with honest stand-ins
	// rather than left out, because clients index into them unconditionally
	return map[string]any{
		"name":        name,
		"model":       name,
		"modified_at": time.Now().UTC().Format(time.RFC3339Nano),
		// Size is required by the schema but meaningless for a remote model;
		// a nonzero placeholder keeps clients from rendering "0 B".
		"size":   1,
		"digest": fmt.Sprintf("%x", []byte(name)),
		"details": map[string]any{
			"parent_model":       "",
			"format":             "api",
			"family":             family,
			"families":           []string{family},
			"parameter_size":     "remote",
			"quantization_level": "none",
		},
	}
}

// =============================================================================
//  show - answers POST /api/show, the detail clients gate features on
// =============================================================================

func (h *Handler) show(w http.ResponseWriter, r *http.Request) {
	// ================================================
	// clients disagree about the field name, so both spellings are accepted
	// and a decode failure is tolerated: an empty name still resolves to the
	// registry's default
	var req struct {
		Model string `json:"model"`
		Name  string `json:"name"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req)
	name := req.Model
	if name == "" {
		name = req.Name
	}

	// ===============================
	// resolving first means an unknown model is refused here rather than
	// answered with a plausible-looking but invented description
	p, upstream, err := h.Registry.Resolve(r.Context(), name)
	if err != nil {
		writeError(w, core.AsError(err))
		return
	}

	// ================================================
	// the resolver hands back an id, not a record, so the provider's own
	// catalogue is searched for the capabilities that go with it
	var found core.Model
	if models, err := p.Models(r.Context()); err == nil {
		for _, m := range models {
			// ===============================
			// providers differ on which of the two ids they list, so a match
			// on either is a match
			if m.UpstreamID == upstream || m.ID == upstream {
				found = m
				break
			}
		}
	}

	// ===============================
	// a provider that cannot list its catalogue can still serve the model, so
	// a bare record is better than refusing a name that resolved
	if found.ID == "" {
		found = core.Model{ID: upstream, Provider: p.Name(), UpstreamID: upstream}
	}

	// ================================================
	// completion is the floor, since a model that could not complete would not
	// be in the catalogue; the rest are advertised only when actually present
	caps := []string{"completion"}
	if found.Supports("tools") {
		caps = append(caps, "tools")
	}
	if found.Supports("vision") {
		caps = append(caps, "vision")
	}

	// ================================================
	// clients read the context length to size their own prompt trimming, so an
	// unknown one is omitted rather than reported as zero
	info := map[string]any{
		"general.architecture": found.Family,
	}
	if found.ContextLen > 0 {
		info["general.context_length"] = found.ContextLen
	}

	// ================================================
	// the local-file fields are answered plainly rather than faked: there is
	// no model file, no template and no license of ours to quote
	writeJSON(w, http.StatusOK, map[string]any{
		"license":      "Served through the upstream provider's own terms.",
		"modelfile":    "# served by subc; no local model file exists",
		"parameters":   "",
		"template":     "",
		"details":      tagEntry(found)["details"],
		"model_info":   info,
		"capabilities": caps,
	})
}
