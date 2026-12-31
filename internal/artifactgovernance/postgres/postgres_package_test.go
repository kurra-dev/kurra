package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/artifactgovernance"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// A package's overrides read together and resolved per version pick what
// GetOverride picks for that version, version by version.
func TestStore_PackageOverridesResolveAsGetOverride(t *testing.T) {
	store, tenantID := connectAndMigrate(t)
	ctx := context.Background()
	name := uniqueName(t)
	past := time.Now().Add(-time.Minute)
	future := time.Now().Add(time.Hour)

	for _, o := range []artifactgovernance.Override{
		{Ecosystem: "npm", Name: name, Decision: policy.Block, Reason: "whole package"},
		{Ecosystem: "npm", Name: name, Version: "1.0.0", Decision: policy.Allow, Reason: "reviewed"},
		{Ecosystem: "npm", Name: name, Version: "1.1.0", Decision: policy.Allow, Reason: "expired", ExpiresAt: &past},
		{Ecosystem: "npm", Name: name, Version: "1.2.0", Decision: policy.Block, Reason: "bad build"},
		{Ecosystem: "npm", Name: name, Version: "1.3.0", Decision: policy.Allow, Reason: "until later", ExpiresAt: &future, Scope: policy.GateAdvisory},
		{Ecosystem: "npm", Name: name + "-other", Version: "1.0.0", Decision: policy.Block, Reason: "another package"},
		{Ecosystem: "go", Name: "github.com/Azure/" + name, Decision: policy.Block, Reason: "bad module"},
		{Ecosystem: "go", Name: "github.com/Azure/" + name, Version: "v1.0.0", Decision: policy.Allow, Reason: "pinned"},
	} {
		if _, err := store.SetOverride(ctx, tenantID, o); err != nil {
			t.Fatalf("SetOverride %+v: %v", o, err)
		}
	}

	cases := []struct {
		ecosystem, name string
		versions        []string
	}{
		{"npm", name, []string{"1.0.0", "1.1.0", "1.2.0", "1.3.0", "2.0.0"}},
		{"npm", name + "-none", []string{"1.0.0"}},
		{"go", "github.com/Azure/" + name, []string{"v1.0.0", "v2.0.0"}},
		{"go", "github.com/!azure/" + name, []string{"v1.0.0", "v2.0.0"}},
	}
	ecosystemRows := map[string][]artifactgovernance.Override{}
	for _, eco := range []string{"npm", "go"} {
		rows, err := store.EcosystemOverrides(ctx, tenantID, eco, false)
		if err != nil {
			t.Fatalf("EcosystemOverrides(%s): %v", eco, err)
		}
		ecosystemRows[eco] = rows
	}
	for _, tc := range cases {
		overrides, err := store.PackageOverrides(ctx, tenantID, tc.ecosystem, tc.name, false)
		if err != nil {
			t.Fatalf("PackageOverrides(%s): %v", tc.name, err)
		}
		for _, v := range tc.versions {
			want, wantFound, _ := store.GetOverride(ctx, tenantID, registry.Artifact{Ecosystem: tc.ecosystem, Name: tc.name, Version: v})
			got, gotFound := artifactgovernance.ResolveOverride(ecosystemRows[tc.ecosystem], tc.ecosystem, tc.name, v)
			if gotFound != wantFound || got.Decision != want.Decision || got.Version != want.Version || got.Reason != want.Reason {
				t.Errorf("%s %s@%s from the ecosystem's rows: %+v (found %v), GetOverride %+v (found %v)", tc.ecosystem, tc.name, v, got, gotFound, want, wantFound)
			}
		}
		for _, v := range tc.versions {
			want, wantFound, err := store.GetOverride(ctx, tenantID, registry.Artifact{Ecosystem: tc.ecosystem, Name: tc.name, Version: v})
			if err != nil {
				t.Fatal(err)
			}
			got, gotFound := artifactgovernance.ResolveOverride(overrides, tc.ecosystem, tc.name, v)
			if gotFound != wantFound || got.Decision != want.Decision || got.Version != want.Version || got.Reason != want.Reason || got.Scope != want.Scope {
				t.Errorf("%s %s@%s: resolved %+v (found %v), GetOverride %+v (found %v)", tc.ecosystem, tc.name, v, got, gotFound, want, wantFound)
			}
		}
	}
}

// A hosted package and the mirrors' package of the same name are overridden
// apart: each lookup reads only its own kind's rows.
func TestStore_HostedAndMirrorOverridesAreApart(t *testing.T) {
	store, tenantID := connectAndMigrate(t)
	ctx := context.Background()
	name := uniqueName(t)
	for _, o := range []artifactgovernance.Override{
		{Ecosystem: "npm-published", Name: name, Version: "1.0.0", Decision: policy.Block, Reason: "hosted build"},
		{Ecosystem: "npm", Name: name, Version: "2.0.0", Decision: policy.Block, Reason: "public build"},
	} {
		if _, err := store.SetOverride(ctx, tenantID, o); err != nil {
			t.Fatalf("SetOverride %+v: %v", o, err)
		}
	}
	for _, tc := range []struct {
		hosted  bool
		version string
		blocked bool
	}{
		{true, "1.0.0", true}, {true, "2.0.0", false},
		{false, "1.0.0", false}, {false, "2.0.0", true},
	} {
		_, found, err := store.GetOverride(ctx, tenantID, registry.Artifact{Ecosystem: "npm", Name: name, Version: tc.version, Hosted: tc.hosted})
		if err != nil {
			t.Fatal(err)
		}
		if found != tc.blocked {
			t.Errorf("GetOverride hosted=%v %s: found %v, want %v", tc.hosted, tc.version, found, tc.blocked)
		}
		for what, read := range map[string]func() ([]artifactgovernance.Override, error){
			"PackageOverrides": func() ([]artifactgovernance.Override, error) {
				return store.PackageOverrides(ctx, tenantID, "npm", name, tc.hosted)
			},
			"EcosystemOverrides": func() ([]artifactgovernance.Override, error) {
				return store.EcosystemOverrides(ctx, tenantID, "npm", tc.hosted)
			},
		} {
			rows, err := read()
			if err != nil {
				t.Fatal(err)
			}
			_, found := artifactgovernance.ResolveOverride(rows, "npm", name, tc.version)
			if found != tc.blocked {
				t.Errorf("%s hosted=%v %s: found %v, want %v", what, tc.hosted, tc.version, found, tc.blocked)
			}
		}
	}
}
