// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/ollamaapi/unsupported.go
// Purpose       : refuses the model-management routes this server has nothing
//                 local to manage
// =============================================================================

package ollamaapi

import (
	// ===============================
	// standard library
	"net/http"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/core"
)

// =============================================================================
//  unsupported - answers pull, push, create, delete and copy with a refusal
// =============================================================================

func (h *Handler) unsupported(w http.ResponseWriter, r *http.Request) {
	// ================================================
	// 501 rather than 404: the route exists and is understood, it simply has
	// no meaning here, and a 404 would read to a client as "not an Ollama
	// server". Naming the path tells the user which call was refused.
	writeError(w, core.Errorf(501, "not_supported",
		"%s is not supported: this server proxies remote subscriptions and does not manage local models", r.URL.Path))
}
