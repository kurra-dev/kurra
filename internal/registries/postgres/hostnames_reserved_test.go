package postgres_test

import (
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// tenantBeside makes another tenant in tenantID's organization.
func (e env) tenantBeside(t *testing.T, tenantID string) string {
	t.Helper()
	ctx := context.Background()
	var org string
	if err := e.db.NewRaw("SELECT organization_id FROM tenants WHERE id = ?", tenantID).Scan(ctx, &org); err != nil {
		t.Fatal(err)
	}
	tn, err := e.ten.CreateTenant(ctx, org, "Beside", uniq("beside"))
	if err != nil {
		t.Fatal(err)
	}
	return tn.ID
}

func (e env) purge(t *testing.T, tenantID string) {
	t.Helper()
	if _, err := e.db.ExecContext(context.Background(), "DELETE FROM tenants WHERE id = ?", tenantID); err != nil {
		t.Fatal(err)
	}
}

// Clients and DNS records go on naming a purged tenant's hosts, so only its
// own organization can be given them again.
func TestAPurgedTenantsHostnamesStayWithItsOrganization(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	gone, other := e.tenant(t), e.tenant(t)
	beside := e.tenantBeside(t, gone)

	slug, label, outside := uniq("img"), uniq("label"), customHost("docker")
	old, err := e.store.Create(ctx, hostMirror(gone, ecosystem.Docker, slug))
	if err != nil {
		t.Fatal(err)
	}
	created := hostMirror(gone, ecosystem.Docker, uniq("img"))
	created.CustomHostname = uniq("created") + "." + baseDomain
	if _, err := e.store.Create(ctx, created); err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{label + "." + baseDomain, outside} {
		if _, err := e.store.SetPrimaryHostname(ctx, gone, old.ID, h, 0); err != nil {
			t.Fatal(err)
		}
	}
	e.purge(t, gone)

	if _, err := e.store.Create(ctx, hostMirror(other, ecosystem.Docker, slug)); !errors.Is(err, registries.ErrConflict) {
		t.Errorf("the platform host, as another organization's: %v, want ErrConflict", err)
	}
	if _, err := e.store.Create(ctx, hostMirror(other, ecosystem.Docker, label)); !errors.Is(err, registries.ErrConflict) {
		t.Errorf("the custom label, as another organization's slug: %v, want ErrConflict", err)
	}
	mine, err := e.store.Create(ctx, hostMirror(other, ecosystem.Docker, uniq("img")))
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{slug + "." + baseDomain, label + "." + baseDomain, created.CustomHostname} {
		if _, err := e.store.SetPrimaryHostname(ctx, other, mine.ID, h, 0); !errors.Is(err, registries.ErrHostnameInUse) {
			t.Errorf("%s, as another organization's custom host: %v, want ErrHostnameInUse", h, err)
		}
	}
	// A host elsewhere is proven by its DNS, whoever had it.
	if _, err := e.store.SetPrimaryHostname(ctx, other, mine.ID, outside, 0); err != nil {
		t.Errorf("a host outside the base domain: %v", err)
	}

	again, err := e.store.Create(ctx, hostMirror(beside, ecosystem.Docker, slug))
	if err != nil {
		t.Fatalf("the same organization, the platform host: %v", err)
	}
	if _, err := e.store.SetPrimaryHostname(ctx, beside, again.ID, label+"."+baseDomain, 0); err != nil {
		t.Errorf("the same organization, the custom label: %v", err)
	}
}

// A refused claim reserves nothing.
func TestARefusedHostnameIsNotReserved(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	first, second := e.tenant(t), e.tenant(t)
	taken := customHost("docker")
	holder := hostMirror(first, ecosystem.Docker, uniq("img"))
	holder.CustomHostname = taken
	if _, err := e.store.Create(ctx, holder); err != nil {
		t.Fatal(err)
	}
	slug := uniq("img")
	refused := hostMirror(second, ecosystem.Docker, slug)
	refused.CustomHostname = taken
	if _, err := e.store.Create(ctx, refused); !errors.Is(err, registries.ErrHostnameInUse) {
		t.Fatalf("a taken host: %v, want ErrHostnameInUse", err)
	}
	if _, err := e.store.Create(ctx, hostMirror(first, ecosystem.Docker, slug)); err != nil {
		t.Errorf("the slug of the refused create: %v", err)
	}
}
