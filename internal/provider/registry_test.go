// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/registry_test.go
// Purpose       : Exercises model-name resolution and catalogue merging
// =============================================================================

package provider_test

import (
	// ===============================
	// standard library
	"context"
	"errors"
	"strings"
	"testing"

	// ===============================
	// own packages
	"github.com/idrak/subc/internal/core"
	"github.com/idrak/subc/internal/provider"
)

// =============================================================================
//  fakeProvider - a catalogue and nothing else; Chat is never called here
// =============================================================================

type fakeProvider struct {
	name   string
	models []core.Model
	err    error
}

func (f fakeProvider) Name() string                                 { return f.name }
func (f fakeProvider) Health(context.Context) error                 { return nil }
func (f fakeProvider) Models(context.Context) ([]core.Model, error) { return f.models, f.err }
func (f fakeProvider) Chat(context.Context, *core.Request) (core.Stream, error) {
	return nil, errors.New("not used")
}

func newRegistry() *provider.Registry {
	r := provider.NewRegistry()
	// UpstreamID is always set by real providers, which normalise their
	// catalogues on construction
	r.Register(fakeProvider{name: "codex", models: []core.Model{{ID: "gpt-5", UpstreamID: "gpt-5-codex"}, {ID: "shared", UpstreamID: "shared"}}})
	r.Register(fakeProvider{name: "claude", models: []core.Model{{ID: "sonnet", UpstreamID: "sonnet"}, {ID: "shared", UpstreamID: "shared"}}})
	return r
}

// =============================================================================
//  TestResolve - the three accepted spellings, and what each one returns
// =============================================================================

func TestResolve(t *testing.T) {
	r := newRegistry()
	r.Alias("GPT-4o", "codex/gpt-5") // alias keys are case-insensitive
	ctx := context.Background()

	cases := []struct {
		in           string
		wantProvider string
		wantUpstream string
	}{
		// explicit prefix: the remainder is passed through untouched, even if
		// the catalogue has never heard of it
		{"codex/gpt-5", "codex", "gpt-5"},
		{"claude/some-new-model", "claude", "some-new-model"},
		// alias, matched without regard to case
		{"gpt-4o", "codex", "gpt-5"},
		{"GPT-4O", "codex", "gpt-5"},
		// bare name, matched on either id and translated to the upstream id
		{"gpt-5", "codex", "gpt-5-codex"},
		{"gpt-5-codex", "codex", "gpt-5-codex"},
		{"SONNET", "claude", "sonnet"},
		// Ollama clients append :latest to everything
		{"sonnet:latest", "claude", "sonnet"},
		{"codex/gpt-5:latest", "codex", "gpt-5"},
		// first registered provider wins an ambiguous bare name
		{"shared", "codex", "shared"},
		// surrounding space is ignored
		{"  sonnet ", "claude", "sonnet"},
	}
	for _, c := range cases {
		p, up, err := r.Resolve(ctx, c.in)
		if err != nil {
			t.Errorf("Resolve(%q): %v", c.in, err)
			continue
		}
		if p.Name() != c.wantProvider || up != c.wantUpstream {
			t.Errorf("Resolve(%q) = %s/%s, want %s/%s", c.in, p.Name(), up, c.wantProvider, c.wantUpstream)
		}
	}
}

func TestResolveErrors(t *testing.T) {
	r := newRegistry()
	cases := []struct {
		in     string
		status int
		code   string
	}{
		{"", 400, "missing_model"},
		{"   ", 400, "missing_model"},
		{"nope/model", 404, "unknown_provider"},
		{"nonexistent", 404, "model_not_found"},
		// only the :latest tag is stripped; any other tag is part of the name
		{"sonnet:7b", 404, "model_not_found"},
	}
	for _, c := range cases {
		_, _, err := r.Resolve(context.Background(), c.in)
		ce := core.AsError(err)
		if err == nil || ce.Status != c.status || ce.Code != c.code {
			t.Errorf("Resolve(%q): err = %v, want %d %s", c.in, err, c.status, c.code)
		}
	}

	// ===============================
	// the not-found message points the caller at what does exist
	_, _, err := r.Resolve(context.Background(), "zzz")
	if !strings.Contains(err.Error(), "gpt-5") {
		t.Errorf("message should list served models: %v", err)
	}
}

func TestResolveSkipsProviderWhoseCatalogueFails(t *testing.T) {
	r := provider.NewRegistry()
	r.Register(fakeProvider{name: "broken", err: errors.New("down")})
	r.Register(fakeProvider{name: "ok", models: []core.Model{{ID: "m", UpstreamID: "m"}}})
	p, _, err := r.Resolve(context.Background(), "m")
	if err != nil || p.Name() != "ok" {
		t.Fatalf("p=%v err=%v", p, err)
	}
}

// =============================================================================
//  TestAllModels - merged, defaulted and sorted
// =============================================================================

func TestAllModelsFillsDefaultsAndSorts(t *testing.T) {
	all, err := newRegistry().AllModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range all {
		got = append(got, m.Provider+"/"+m.ID)
		if m.UpstreamID == "" {
			t.Errorf("%s has no UpstreamID", m.ID)
		}
	}
	want := "claude/shared,claude/sonnet,codex/gpt-5,codex/shared"
	if strings.Join(got, ",") != want {
		t.Errorf("got %v\nwant %s", got, want)
	}
}

func TestAllModelsErrorsOnlyWhenEveryProviderFails(t *testing.T) {
	r := provider.NewRegistry()
	r.Register(fakeProvider{name: "a", err: errors.New("down")})
	if _, err := r.AllModels(context.Background()); err == nil {
		t.Fatal("all providers failing should be an error")
	}

	r.Register(fakeProvider{name: "b", models: []core.Model{{ID: "m"}}})
	if all, err := r.AllModels(context.Background()); err != nil || len(all) != 1 {
		t.Fatalf("partial failure should still list: %v %v", all, err)
	}

	// ===============================
	// a registry with no providers lists nothing and that is not a failure
	if all, err := provider.NewRegistry().AllModels(context.Background()); err != nil || len(all) != 0 {
		t.Fatalf("empty: %v %v", all, err)
	}
}

// =============================================================================
//  TestRegister - replacing keeps the original position
// =============================================================================

func TestRegisterReplacesWithoutReordering(t *testing.T) {
	r := newRegistry()
	r.Register(fakeProvider{name: "codex", models: []core.Model{{ID: "new"}}})

	ps := r.Providers()
	if len(ps) != 2 || ps[0].Name() != "codex" {
		t.Fatalf("providers = %v", ps)
	}
	if got, _ := r.Get("codex"); got == nil {
		t.Fatal("Get failed")
	}
	if _, ok := r.Get("missing"); ok {
		t.Fatal("Get of unknown name should report false")
	}
	ms, _ := ps[0].Models(context.Background())
	if ms[0].ID != "new" {
		t.Errorf("replacement not in effect: %v", ms)
	}
}
