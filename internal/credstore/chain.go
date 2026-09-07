// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/credstore/chain.go
// Purpose       : A Source that takes the first of several that holds anything
// =============================================================================

package credstore

import (
	// ===============================
	// standard library
	"errors"
)

// =============================================================================
//  Chain - orders the places a credential might be, and remembers the winner
// =============================================================================

// Chain tries each source in order and uses the first that yields a
// credential. Save goes back to whichever source Load succeeded from, so a
// refresh never migrates the user's credential between stores.
type Chain struct {
	// ================================================
	// order is the policy: our own store first, the vendor CLI's after it

	Sources []Source

	// ================================================
	// remembering the winner is what stops a refresh writing the user's
	// credential into a store they never chose
	chosen Source
}

// =============================================================================
//  Chain.Describe - names the source in play, or the ones still in the running
// =============================================================================

func (c *Chain) Describe() string {
	// ===============================
	// once a source has answered, that is the only one worth naming
	if c.chosen != nil {
		return c.chosen.Describe()
	}

	// ===============================
	// before the first Load there is no answer yet, so list the candidates
	// rather than pretending to know
	names := make([]string, 0, len(c.Sources))
	for _, s := range c.Sources {
		names = append(names, s.Describe())
	}
	return "one of: " + joinComma(names)
}

// =============================================================================
//  Chain.Load - the first credential found, in the order the caller set
// =============================================================================

func (c *Chain) Load() (Token, error) {
	// ===============================
	// a real fault in an early source is worth reporting if nothing later
	// succeeds, so it is held rather than thrown away
	var firstErr error

	// ================================================
	// walking the sources in preference order
	for _, s := range c.Sources {
		// ===============================
		// asking this source for what it holds
		t, err := s.Load()

		// ===============================
		// the first success settles it, and fixes where a later Save goes
		if err == nil {
			c.chosen = s
			return t, nil
		}

		// ===============================
		// "not logged in here" is expected and keeps the walk going; a broken
		// file or a Keychain refusal is not, and is kept for the caller
		if !errors.Is(err, ErrNotFound) && firstErr == nil {
			firstErr = err
		}
	}

	// ===============================
	// a genuine fault explains the absence better than the plain sentinel
	if firstErr != nil {
		return Token{}, firstErr
	}

	// ===============================
	// nowhere holds a credential, so the user has signed in nowhere
	return Token{}, ErrNotFound
}

// =============================================================================
//  Chain.Save - writes back only to the source the credential came from
// =============================================================================

func (c *Chain) Save(t Token) error {
	// ===============================
	// the chosen source is the user's own choice of store; honouring it is
	// what stops a refresh moving their credential somewhere else
	if c.chosen != nil {
		return c.chosen.Save(t)
	}

	// ===============================
	// saving before any Load would be a guess at where this belongs, and
	// guessing wrong writes a credential into the wrong CLI's file
	return errors.New("no credential source selected")
}

// =============================================================================
//  joinComma - the source names as one readable list for Describe
// =============================================================================

func joinComma(s []string) string {
	// ===============================
	// building the list, with the separator only between entries
	out := ""
	for i, v := range s {
		if i > 0 {
			out += ", "
		}
		out += v
	}
	return out
}
