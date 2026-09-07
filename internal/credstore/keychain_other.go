//go:build !darwin

package credstore

// The Keychain source is a no-op away from macOS; the Chain falls through to
// the file-backed source.
func keychainGet(service string) (string, error) { return "", ErrNotFound }

func keychainSet(service, value string) error { return ErrNotFound }
