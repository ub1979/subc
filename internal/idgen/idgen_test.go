// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/idgen/idgen_test.go
// Purpose       : Exercises identifier shape and uniqueness
// =============================================================================

package idgen

import (
	// ===============================
	// standard library
	"regexp"
	"strings"
	"testing"
)

func TestNewHasPrefixAndIsUnique(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 1000; i++ {
		id := New("chatcmpl")
		if !strings.HasPrefix(id, "chatcmpl-") || len(id) != len("chatcmpl-")+24 {
			t.Fatalf("bad id %q", id)
		}
		if seen[id] {
			t.Fatalf("duplicate id %q", id)
		}
		seen[id] = true
	}
}

func TestUUIDIsVersion4(t *testing.T) {
	// ===============================
	// the version and variant nibbles are what make this a valid v4 UUID,
	// which the Codex backend's session header expects
	re := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	for i := 0; i < 200; i++ {
		if id := UUID(); !re.MatchString(id) {
			t.Fatalf("not a v4 UUID: %q", id)
		}
	}
}
