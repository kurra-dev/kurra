package postgres_test

import (
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// A removed tenant's mirrors and hosted registries, path- and
// hostname-addressed, resolve like a removed registry (the callers answer
// 404), come back with the tenant, and are gone with a purge.
func TestRemovedTenantRegistriesDoNotResolve(t *testing.T) {
	e := setup(t)
	ctx := context.Background()

	o, err := e.org.CreateOrganization(ctx, "Resolve")
	if err != nil {
		t.Fatal(err)
	}
	tn, err := e.ten.CreateTenant(ctx, o.ID, "Team", uniq("resolve"))
	if err != nil {
		t.Fatal(err)
	}

	pathMirror, err := e.store.Create(ctx, mirror(tn.ID, ecosystem.NPM, uniq("npm-mirror")))
	if err != nil {
		t.Fatal(err)
	}
	pathHosted, err := e.store.Create(ctx, registries.Registry{
		TenantID: tn.ID, Ecosystem: ecosystem.NPM, Kind: registries.KindHosted, Slug: uniq("npm-hosted"), DisplayName: "hosted",
	})
	if err != nil {
		t.Fatal(err)
	}
	hostMirrorReg, err := e.store.Create(ctx, hostMirror(tn.ID, ecosystem.Docker, uniq("docker-mirror")))
	if err != nil {
		t.Fatal(err)
	}
	hostHosted, err := e.store.Create(ctx, registries.Registry{
		TenantID: tn.ID, Ecosystem: ecosystem.Docker, Kind: registries.KindHosted, Slug: uniq("docker-hosted"), DisplayName: "hosted",
	})
	if err != nil {
		t.Fatal(err)
	}

	// One registry of the tenant is removed on its own, which does not stop
	// the purge from listing it.
	removed, err := e.store.Create(ctx, mirror(tn.ID, ecosystem.PyPI, uniq("pypi-mirror")))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Remove(ctx, tn.ID, removed.ID); err != nil {
		t.Fatal(err)
	}

	resolveAll := func(r *registries.Resolver) map[string]error {
		out := map[string]error{}
		_, out["path mirror"] = r.ResolvePath(ctx, tn.ID, ecosystem.NPM, pathMirror.Slug)
		_, out["path hosted"] = r.ResolvePath(ctx, tn.ID, ecosystem.NPM, pathHosted.Slug)
		_, out["host mirror"] = r.ResolveHost(ctx, hostMirrorReg.Hostname)
		_, out["host hosted"] = r.ResolveHost(ctx, hostHosted.Hostname)
		return out
	}
	want := func(t *testing.T, got map[string]error, wantErr error) {
		t.Helper()
		for name, err := range got {
			if wantErr == nil && err != nil || wantErr != nil && !errors.Is(err, wantErr) {
				t.Errorf("%s: got %v, want %v", name, err, wantErr)
			}
		}
	}

	// No cache, so every call reads the database.
	fresh := registries.NewResolver(e.store, registries.WithResolverTTL(0))
	want(t, resolveAll(fresh), nil)

	if err := e.ten.DeleteTenant(ctx, tn.ID); err != nil {
		t.Fatal(err)
	}
	want(t, resolveAll(fresh), registries.ErrRemoved)

	// A cached resolution is dropped by InvalidateTenant, not only by the TTL.
	cached := registries.NewResolver(e.store)
	if err := e.ten.DeleteTenant(ctx, tn.ID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
	want(t, resolveAll(cached), registries.ErrRemoved)

	restored, err := e.ten.RestoreTenant(ctx, o.ID, tn.ID)
	if err != nil || restored.ID != tn.ID {
		t.Fatalf("restore: %+v, %v", restored, err)
	}
	want(t, resolveAll(fresh), nil)
	// Still cached as removed on this instance until it is told otherwise.
	want(t, resolveAll(cached), registries.ErrRemoved)
	cached.InvalidateTenant(tn.ID)
	want(t, resolveAll(cached), nil)

	ids, err := e.store.ListIDs(ctx, tn.ID)
	if err != nil || len(ids) != 5 {
		t.Fatalf("ListIDs = %v, %v; want all five registries, removed one included", ids, err)
	}

	// Purged: the registries go with the tenant.
	if err := e.ten.DeleteTenant(ctx, tn.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ten.BeginTenantPurge(ctx, o.ID, tn.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.ten.FinishTenantPurge(ctx, o.ID, tn.ID); err != nil {
		t.Fatal(err)
	}
	if ids, err := e.store.ListIDs(ctx, tn.ID); err != nil || len(ids) != 0 {
		t.Fatalf("ListIDs after the purge = %v, %v", ids, err)
	}
	want(t, resolveAll(fresh), registries.ErrNotFound)
}
