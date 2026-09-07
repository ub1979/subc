// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/peeker.go
// Purpose       : The optional contract for reading a credential cheaply
// =============================================================================

package provider

import (
	// ===============================
	// own packages
	"github.com/idrak/subc/internal/credstore"
)

// =============================================================================
//  Peeker - a provider whose credential can be looked at without spending it
// =============================================================================

// Peeker is implemented by providers whose credential can be inspected without
// spending a refresh.
type Peeker interface {
	// ================================================
	// a refresh is a request the vendor counts and may rate limit, so the
	// status surfaces need a way to read the token without triggering one
	PeekCredential() (credstore.Token, error)
}
