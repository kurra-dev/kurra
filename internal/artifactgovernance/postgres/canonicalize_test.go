package postgres_test

import (
	"context"
	"testing"

	"github.com/kurra-dev/kurra/internal/artifactgovernance"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// Rows an older version stored as typed match nothing. After the rewrite they
// do, one is left per package, and a second run changes nothing.
func TestCanonicalizeOverrides(t *testing.T) {
	store, tenantID := connectAndMigrate(t)
	ctx := context.Background()
	for _, r := range [][4]string{
		{"pypi", "Flask_Login", "", "block"},
		{"nuget", "Newtonsoft.Json", "13.0", "block"},
		{"composer", "Monolog/Monolog", "", "block"},
		{"composer", "monolog/monolog", "", "allow"},
		{"npm", "JSONStream", "", "block"},
	} {
		if _, err := rawDB(t).ExecContext(ctx,
			`INSERT INTO artifact_governance_overrides (tenant_id, ecosystem, name, version, decision, reason) VALUES (?, ?, ?, NULLIF(?, ''), ?, 'r')`,
			tenantID, r[0], r[1], r[2], r[3]); err != nil {
			t.Fatal(err)
		}
	}
	blocked := func(eco, name, version string) bool {
		o, found, err := store.GetOverride(ctx, tenantID, registry.Artifact{Ecosystem: eco, Name: name, Version: version})
		if err != nil {
			t.Fatal(err)
		}
		return found && o.Decision == policy.Block
	}
	if blocked("pypi", "flask-login", "1.0") {
		t.Fatal("the row already matches: this test proves nothing")
	}

	changes, err := store.CanonicalizeOverrides(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var mine []artifactgovernance.Respelled
	for _, c := range changes { // the database is shared with other tests' tenants
		if c.TenantID == tenantID {
			mine = append(mine, c)
		}
	}
	if len(mine) != 4 {
		t.Fatalf("changes = %+v, want three renamed and one dropped", mine)
	}
	for _, p := range [][3]string{{"pypi", "flask-login", "1.0"}, {"nuget", "newtonsoft.json", "13.0.0"}, {"composer", "monolog/monolog", "3.0.0"}, {"npm", "JSONStream", "1.0.0"}} {
		if !blocked(p[0], p[1], p[2]) {
			t.Errorf("%s %s is not blocked", p[0], p[1])
		}
	}
	rows, err := store.ListOverrides(ctx, tenantID)
	if err != nil || len(rows) != 4 {
		t.Fatalf("overrides = %+v, %v, want 4", rows, err)
	}
	again, err := store.CanonicalizeOverrides(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range again {
		if c.TenantID == tenantID {
			t.Errorf("a second run changed %+v", c)
		}
	}
}

// GetOverride chooses as ResolveOverride does.
func TestGetOverride_AgreesWithResolveOverride(t *testing.T) {
	store, tenantID := connectAndMigrate(t)
	ctx := context.Background()
	for _, o := range []artifactgovernance.Override{
		{Ecosystem: "npm", Name: "narrow", Decision: policy.Block},
		{Ecosystem: "npm", Name: "narrow", Version: "1.0.0", Decision: policy.Allow, Scope: policy.GateMinAge},
		{Ecosystem: "npm", Name: "full", Decision: policy.Block},
		{Ecosystem: "npm", Name: "full", Version: "1.0.0", Decision: policy.Allow},
		{Ecosystem: "npm", Name: "version", Decision: policy.Allow},
		{Ecosystem: "npm", Name: "version", Version: "1.0.0", Decision: policy.Block},
		{Ecosystem: "npm", Name: "scoped", Decision: policy.Allow},
		{Ecosystem: "npm", Name: "scoped", Version: "1.0.0", Decision: policy.Allow, Scope: policy.GateLicense},
		{Ecosystem: "cargo", Name: "Serde_Json", Decision: policy.Block},
		{Ecosystem: "cargo", Name: "Tokio_Util", Decision: policy.Allow},
	} {
		if _, err := store.SetOverride(ctx, tenantID, o); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		eco, name, version string
		found              bool
		want               policy.Decision
		scope              string
	}{
		{"npm", "narrow", "1.0.0", true, policy.Block, "all"},
		{"npm", "full", "1.0.0", true, policy.Allow, "all"},
		{"npm", "full", "2.0.0", true, policy.Block, "all"},
		{"npm", "version", "1.0.0", true, policy.Block, "all"},
		{"npm", "scoped", "1.0.0", true, policy.Allow, policy.GateLicense},
		{"cargo", "serde-json", "1.0.0", true, policy.Block, "all"},
		{"cargo", "tokio-util", "1.0.0", false, 0, ""},
	} {
		one, found, err := store.GetOverride(ctx, tenantID, registry.Artifact{Ecosystem: tc.eco, Name: tc.name, Version: tc.version})
		if err != nil {
			t.Fatal(err)
		}
		rows, err := store.PackageOverrides(ctx, tenantID, tc.eco, tc.name, false)
		if err != nil {
			t.Fatal(err)
		}
		resolved, resolvedFound := artifactgovernance.ResolveOverride(rows, tc.eco, tc.name, tc.version)
		if found != tc.found || resolvedFound != tc.found || one.Decision != tc.want || resolved.Decision != tc.want || one.Scope != tc.scope || resolved.Scope != tc.scope {
			t.Errorf("%s %s@%s: GetOverride = %v %v %q, ResolveOverride = %v %v %q, want %v %v %q", tc.eco, tc.name, tc.version,
				found, one.Decision, one.Scope, resolvedFound, resolved.Decision, resolved.Scope, tc.found, tc.want, tc.scope)
		}
	}
}
