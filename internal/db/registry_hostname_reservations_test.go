package db_test

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/db/migrationtest"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// The migration reserves the hosts registries already have under the base
// domain, released ones included, and those the audit log has of tenants
// purged before it, but none elsewhere.
func TestHostnameReservationsBackfill(t *testing.T) {
	database := migrationtest.ScratchDatabase(t)
	ctx := context.Background()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := database.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	run := func(direction string) {
		t.Helper()
		b, err := os.ReadFile("migrations/20261219130000_registry_hostname_reservations.tx." + direction + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		exec(string(b))
	}
	run("down")

	organization, err := orgpg.New(database).CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", uniqueSlug())
	if err != nil {
		t.Fatal(err)
	}
	r, err := registriespg.New(database, "registry.example.com").Create(ctx, registries.Registry{
		TenantID: tenant.ID, Ecosystem: ecosystem.Docker, Kind: registries.KindMirror,
		Slug: "platform", DisplayName: "platform", UpstreamURL: "https://upstream.example.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	for host, released := range map[string]string{
		"label.registry.example.com":    "NULL",
		"released.registry.example.com": "now()",
		"docker.acme.example.org":       "NULL",
	} {
		exec(`INSERT INTO registry_hostnames (hostname, registry_id, tenant_id, kind, is_primary, released_at)
		      VALUES (?, ?, ?, 'custom', false, `+released+`)`, host, r.ID, tenant.ID)
	}

	purgedOrg, purged := uuid.NewString(), uuid.NewString()
	event := func(tenantID, orgID, action, metadata string) {
		t.Helper()
		exec(`INSERT INTO audit_events (tenant_id, organization_id, action, metadata) VALUES (?, ?, ?, ?::jsonb)`, tenantID, orgID, action, metadata)
	}
	event(purged, "", "registry.create", `{"slug": "gone", "ecosystem": "docker", "hostname": "gone-label.registry.example.com"}`)
	event(purged, "", "registry.create", `{"slug": "gone-chart", "ecosystem": "helm", "settings": {"oci": true}}`)
	event(purged, "", "registry.create", `{"slug": "path-chart", "ecosystem": "helm"}`)
	event(purged, "", "registry.create", `{"slug": "path", "ecosystem": "npm"}`)
	event(purged, "", "registry.create", `{"slug": "platform", "ecosystem": "docker"}`) // since taken by Acme
	event(purged, "", "registry.hostname_change", `{"changes": {"hostname": {"old": "x", "new": "gone-later.registry.example.com"}}}`)
	event(purged, "", "registry.hostname_change", `{"changes": {"hostname": {"old": "x", "new": "docker.gone.example.org"}}}`)
	event(purged, purgedOrg, "tenant.purge", `{}`)
	event(purged, purgedOrg, "tenant.purge_complete", `{}`)
	run("up")

	for org, want := range map[string][]string{
		organization.ID: {"label.registry.example.com", "platform.registry.example.com", "released.registry.example.com"},
		purgedOrg: {
			"gone-chart.registry.example.com", "gone-label.registry.example.com",
			"gone-later.registry.example.com", "gone.registry.example.com",
		},
	} {
		var got []string
		if err := database.NewRaw(`SELECT hostname FROM registry_hostname_reservations WHERE organization_id = ? ORDER BY hostname COLLATE "C"`, org).Scan(ctx, &got); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, want) {
			t.Errorf("reserved = %v, want %v", got, want)
		}
	}
}
