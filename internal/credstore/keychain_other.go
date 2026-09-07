//go:build !darwin

// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/credstore/keychain_other.go
// Purpose       : The empty Keychain, for every platform that has no Keychain
// =============================================================================

package credstore

// =============================================================================
//  keychainGet - always reports nothing stored away from macOS
// =============================================================================

// The Keychain source is a no-op away from macOS; the Chain falls through to
// the file-backed source.
func keychainGet(service string) (string, error) { return "", ErrNotFound }

// =============================================================================
//  keychainSet - nowhere to write, so the caller's Save is a no-op here
// =============================================================================

func keychainSet(service, value string) error { return ErrNotFound }
