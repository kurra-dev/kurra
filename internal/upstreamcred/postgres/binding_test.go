package postgres_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

func (e env) createBound(t *testing.T, tenantID, name string, allowed ...string) upstreamcred.Credential {
	t.Helper()
	c, err := e.cred.Create(context.Background(), tenantID, upstreamcred.New{
		Name: name, Scheme: upstreamcred.SchemeBearer, Secret: "s", AllowedUpstreams: allowed,
	})
	if err != nil {
		t.Fatalf("Create(%s): %v", name, err)
	}
	return c
}

func TestCreate_RequiresAllowedUpstreams(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	for name, allowed := range map[string][]string{
		"none":      nil,
		"empty":     {},
		"a query":   {"https://h.example.com/a?x=1"},
		"tomcat":    {"https://h.example.com/a/..;/b"},
		"user info": {"https://u:p@h.example.com"},
	} {
		_, err := e.cred.Create(context.Background(), tenantID, upstreamcred.New{
			Name: uniq(name), Scheme: upstreamcred.SchemeBearer, Secret: "s", AllowedUpstreams: allowed,
		})
		var inv *upstreamcred.InvalidError
		if !errors.As(err, &inv) || inv.Field != "allowed_upstreams" {
			t.Errorf("%s: Create = %v, want an allowed_upstreams InvalidError", name, err)
		}
	}
	c := e.createBound(t, tenantID, "canon", "HTTPS://B.example.com:443/repo/", "https://a.example.com", "https://b.example.com/repo")
	if got := strings.Join(c.AllowedUpstreams, " "); got != "https://a.example.com https://b.example.com/repo" {
		t.Errorf("stored allowed_upstreams = %q", got)
	}
}

func TestResolve_ReturnsAllowedUpstreams(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	c := e.createBound(t, tenantID, "resolved", "https://a.example.com/x")

	r, err := e.cred.Resolve(ctx, tenantID, c.ID)
	if err != nil || len(r.AllowedUpstreams) != 1 || r.AllowedUpstreams[0] != "https://a.example.com/x" {
		t.Fatalf("Resolve = %+v, %v", r, err)
	}
	got, _ := e.cred.Get(ctx, tenantID, c.ID)
	page, _ := e.cred.List(ctx, tenantID, upstreamcred.ListFilter{})
	if len(got.AllowedUpstreams) != 1 || len(page.Records) != 1 || len(page.Records[0].AllowedUpstreams) != 1 {
		t.Fatalf("Get/List lost the binding: %+v %+v", got, page.Records)
	}
}

func TestUpdate_RebindNeedsSecretOnlyToWiden(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	c := e.createBound(t, tenantID, "rebind", "https://a.example.com", "https://b.example.com/repo")

	needsSecret := func(next []string) {
		t.Helper()
		_, err := e.cred.Update(ctx, tenantID, c.ID, upstreamcred.Update{AllowedUpstreams: &next})
		var inv *upstreamcred.InvalidError
		if !errors.As(err, &inv) || inv.Field != "secret" {
			t.Errorf("Update(%v) without a secret = %v, want a secret InvalidError", next, err)
		}
	}
	needsSecret([]string{"https://a.example.com", "https://b.example.com/repo", "https://evil.example.com"})
	needsSecret([]string{"https://evil.example.com"})
	needsSecret([]string{"https://b.example.com"}) // wider path

	// Narrowing needs none.
	narrow := []string{"https://a.example.com/team"}
	u, err := e.cred.Update(ctx, tenantID, c.ID, upstreamcred.Update{AllowedUpstreams: &narrow})
	if err != nil || len(u.AllowedUpstreams) != 1 || u.AllowedUpstreams[0] != "https://a.example.com/team" {
		t.Fatalf("narrowing without a secret: %+v, %v", u, err)
	}

	// Widening with the secret replaces the stored secret and the binding.
	wide, secret := []string{"https://c.example.com"}, "rotated"
	u, err = e.cred.Update(ctx, tenantID, c.ID, upstreamcred.Update{AllowedUpstreams: &wide, Secret: &secret})
	if err != nil || u.AllowedUpstreams[0] != "https://c.example.com" {
		t.Fatalf("widening with a secret: %+v, %v", u, err)
	}
	r, _ := e.cred.Resolve(ctx, tenantID, c.ID)
	if r.Secret != "rotated" {
		t.Fatalf("secret = %q", r.Secret)
	}

	// The same list in other spellings is not a change.
	same := []string{"HTTPS://C.example.com:443/"}
	if _, err := e.cred.Update(ctx, tenantID, c.ID, upstreamcred.Update{AllowedUpstreams: &same}); err != nil {
		t.Fatalf("an unchanged binding in another spelling: %v", err)
	}
}

func TestUpdate_NarrowingBlockedByRemovedRegistry(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	c := e.createBound(t, tenantID, "pinned", "https://registry.example.com")
	r, err := e.mirror(tenantID, uniq("m"), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.regs.Remove(ctx, tenantID, r.ID); err != nil {
		t.Fatal(err)
	}

	narrow := []string{"https://registry.example.com/other"}
	_, err = e.cred.Update(ctx, tenantID, c.ID, upstreamcred.Update{AllowedUpstreams: &narrow})
	var inUse *upstreamcred.BindingInUseError
	if !errors.As(err, &inUse) || len(inUse.RegistryIDs) != 1 || inUse.RegistryIDs[0] != r.ID {
		t.Fatalf("narrowing = %v, want BindingInUseError(%s)", err, r.ID)
	}
	// Restoring still works afterwards.
	if _, err := e.regs.Restore(ctx, tenantID, r.ID, time.Now()); err != nil {
		t.Fatalf("Restore: %v", err)
	}
}

// The migration binds each credential to exactly the upstream urls of the
// registries that reference it, in any state, and leaves an unreferenced one
// empty.
func TestMigration_BackfillBindsToReferencingRegistries(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	used := e.createBound(t, tenantID, "used", "https://unrelated.example.com")
	unused := e.createBound(t, tenantID, "unused", "https://unrelated.example.com")

	r1, err := e.regs.Create(ctx, registries.Registry{
		TenantID: tenantID, Ecosystem: ecosystem.NPM, Kind: registries.KindMirror, Slug: uniq("a"), DisplayName: "a",
		UpstreamURL: "https://unrelated.example.com", UpstreamCredentialID: used.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Written below the binding check, as a pre-migration row would be.
	for _, url := range []string{"https://registry.example.com/path/", "https://other.example.com"} {
		if _, err := e.db.ExecContext(ctx,
			`INSERT INTO registries (tenant_id, ecosystem, kind, addressing, slug, display_name, upstream_url, upstream_credential_id, settings)
			 VALUES (?, 'npm', 'mirror', 'path', ?, 'x', ?, ?, '{}'::jsonb)`, tenantID, uniq("legacy"), url, used.ID); err != nil {
			t.Fatalf("insert legacy registry: %v", err)
		}
	}
	if _, err := e.regs.Remove(ctx, tenantID, r1.ID); err != nil {
		t.Fatal(err)
	}

	script, err := os.ReadFile("../../db/migrations/20261020150000_credential_allowed_upstreams.tx.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	_, backfill, found := strings.Cut(string(script), "UPDATE registry_credentials")
	if !found {
		t.Fatal("backfill statement not found in the migration")
	}
	if _, err := e.db.ExecContext(ctx, "UPDATE registry_credentials"+backfill); err != nil {
		t.Fatalf("backfill: %v", err)
	}

	gotUsed, _ := e.cred.Get(ctx, tenantID, used.ID)
	want := "https://other.example.com https://registry.example.com/path https://unrelated.example.com"
	if got := strings.Join(gotUsed.AllowedUpstreams, " "); got != want {
		t.Errorf("used credential bound to %q, want %q", got, want)
	}
	gotUnused, _ := e.cred.Get(ctx, tenantID, unused.ID)
	if len(gotUnused.AllowedUpstreams) != 0 {
		t.Errorf("unreferenced credential bound to %v, want none", gotUnused.AllowedUpstreams)
	}
	for _, url := range []string{"https://unrelated.example.com", "https://registry.example.com/path/x", "https://other.example.com"} {
		if !upstreamcred.BoundTo(gotUsed.AllowedUpstreams, url) {
			t.Errorf("backfilled binding does not cover %s", url)
		}
	}
}
