package provider

import (
	"context"
	"errors"
	"time"

	"github.com/idrak/subc/internal/credstore"
)

// Peeker is implemented by providers whose credential can be inspected without
// spending a refresh.
type Peeker interface {
	PeekCredential() (credstore.Token, error)
}

// Status describes one provider's sign-in state. It never performs a refresh
// or a network call, so it is safe to call on every page load.
func Status(p Provider) AuthStatus {
	st := AuthStatus{Provider: p.Name(), DisplayName: p.Name()}

	auth, canAuth := p.(Authenticator)
	if canAuth {
		if d := auth.AuthDescriptor(); d != nil {
			st.CanSignIn = true
			st.DisplayName = d.DisplayName
		}
	}

	peeker, ok := p.(Peeker)
	if !ok {
		// Providers with no credential concept (mock, subprocess) are ready or
		// not on their own terms.
		if err := p.Health(context.Background()); err != nil {
			st.Error = err.Error()
		} else {
			st.SignedIn = true
		}
		return st
	}

	tok, err := peeker.PeekCredential()
	if err != nil {
		if !errors.Is(err, credstore.ErrNotFound) {
			st.Error = err.Error()
		}
		return st
	}

	st.SignedIn = tok.AccessToken != ""
	st.Plan = tok.Plan
	if !tok.Expires.IsZero() {
		st.Expires = tok.Expires.UTC().Format(time.RFC3339)
	}
	if canAuth {
		st.Source = auth.CredentialSource()
	}
	return st
}
