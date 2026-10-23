package postgres_test

import (
	"context"
	"sort"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
)

func hostnameSeedCount() (n int) {
	for _, s := range registries.SeedMirrors {
		if s.Slug == "" {
			n++
		}
	}
	return n
}

func TestEnsureSeedMirrorsAgainstPostgres(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	other := e.tenant(t)

	res, err := registries.EnsureSeedMirrors(ctx, e.store, tenantID)
	if err != nil || len(res.Created) != len(registries.SeedMirrors) {
		t.Fatalf("first run: created %d, err %v; want %d", len(res.Created), err, len(registries.SeedMirrors))
	}
	for _, s := range registries.SeedMirrors {
		var found *registries.Registry
		for i, r := range res.Created {
			if r.SeedKey == s.Key {
				found = &res.Created[i]
			}
		}
		if found == nil {
			t.Fatalf("seed %s not created", s.Key)
		}
		if found.Kind != registries.KindMirror || found.State != registries.StateActive || found.UpstreamURL != s.UpstreamURL || found.Ecosystem != s.Ecosystem {
			t.Errorf("seed %s: unexpected row %+v", s.Key, found)
		}
		if s.Slug != "" && found.Slug != s.Slug {
			t.Errorf("seed %s slug = %q, want %q", s.Key, found.Slug, s.Slug)
		}
		if s.Slug == "" && (found.Hostname == "" || found.Addressing != registries.AddressingHostname) {
			t.Errorf("seed %s should be hostname-addressed: %+v", s.Key, found)
		}
	}

	page, err := e.store.List(ctx, tenantID, registries.ListFilter{Limit: 100})
	if err != nil || len(page.Records) != len(registries.SeedMirrors) {
		t.Fatalf("List: %d rows, err %v", len(page.Records), err)
	}

	// Idempotent.
	res, err = registries.EnsureSeedMirrors(ctx, e.store, tenantID)
	if err != nil || len(res.Created) != 0 {
		t.Fatalf("second run created %d, err %v", len(res.Created), err)
	}

	// A removed default stays removed.
	npmjs, err := e.store.GetBySlug(ctx, tenantID, ecosystem.NPM, "npmjs")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Remove(ctx, tenantID, npmjs.ID); err != nil {
		t.Fatal(err)
	}
	res, err = registries.EnsureSeedMirrors(ctx, e.store, tenantID)
	if err != nil || len(res.Created) != 0 {
		t.Fatalf("run after removal created %d, err %v", len(res.Created), err)
	}
	keys, err := e.store.ListSeedKeys(ctx, tenantID)
	if err != nil || len(keys) != len(registries.SeedMirrors) {
		t.Fatalf("ListSeedKeys = %v, %v; removed seed must still count", keys, err)
	}

	// Another tenant is untouched by all of the above.
	if keys, _ := e.store.ListSeedKeys(ctx, other); len(keys) != 0 {
		t.Fatalf("other tenant has seeds %v", keys)
	}
	res, err = registries.EnsureSeedMirrors(ctx, e.store, other)
	if err != nil || len(res.Created) != len(registries.SeedMirrors) {
		t.Fatalf("other tenant: created %d, err %v", len(res.Created), err)
	}
}

func TestEnsureSeedMirrorsWithoutBaseDomainThenWithIt(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)

	noDomain := registriespg.New(e.db, "")
	res, err := registries.EnsureSeedMirrors(ctx, noDomain, tenantID)
	if err != nil {
		t.Fatal(err)
	}
	if res.SkippedBaseDomain != hostnameSeedCount() || len(res.Created) != len(registries.SeedMirrors)-hostnameSeedCount() {
		t.Fatalf("created %d, skipped %d", len(res.Created), res.SkippedBaseDomain)
	}

	res, err = registries.EnsureSeedMirrors(ctx, e.store, tenantID)
	if err != nil || len(res.Created) != hostnameSeedCount() {
		t.Fatalf("with base domain: created %d, err %v; want %d", len(res.Created), err, hostnameSeedCount())
	}
	for _, r := range res.Created {
		if r.Hostname == "" {
			t.Errorf("hostname seed without hostname: %+v", r)
		}
	}
}

func TestEnsureSeedMirrorsLeavesAdminRowAlone(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)

	own, err := e.store.Create(ctx, mirror(tenantID, ecosystem.PyPI, "pypi"))
	if err != nil {
		t.Fatal(err)
	}
	res, err := registries.EnsureSeedMirrors(ctx, e.store, tenantID)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Conflicts) != 1 || res.Conflicts[0] != "pypi" {
		t.Fatalf("conflicts = %v, want [pypi]", res.Conflicts)
	}
	got, err := e.store.Get(ctx, tenantID, own.ID)
	if err != nil || got.SeedKey != "" || got.UpstreamURL != own.UpstreamURL {
		t.Fatalf("admin row changed: %+v, %v", got, err)
	}
}

func TestEnsureSeedMirrorsConcurrentRuns(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)

	const runs = 4
	errs := make(chan error, runs)
	for range runs {
		go func() {
			_, err := registries.EnsureSeedMirrors(ctx, e.store, tenantID)
			errs <- err
		}()
	}
	for range runs {
		if err := <-errs; err != nil {
			t.Fatalf("concurrent run: %v", err)
		}
	}
	keys, err := e.store.ListSeedKeys(ctx, tenantID)
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(keys)
	if len(keys) != len(registries.SeedMirrors) {
		t.Fatalf("seed keys = %v, want %d unique", keys, len(registries.SeedMirrors))
	}
}

// scopedBackfill limits the tenants a backfill visits so a test never
// seeds tenants it does not own in the shared database.
type scopedBackfill struct {
	*registriespg.Store
	ids []string
}

func (s scopedBackfill) ListSeedCandidateTenants(_ context.Context, afterID string, limit int) ([]string, error) {
	var out []string
	for _, id := range s.ids {
		if id > afterID && len(out) < limit {
			out = append(out, id)
		}
	}
	return out, nil
}

func TestBackfillSeedMirrors(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	a, b := e.tenant(t), e.tenant(t)
	ids := []string{a, b}
	sort.Strings(ids)

	created, failed, err := registries.BackfillSeedMirrors(ctx, scopedBackfill{e.store, ids})
	if err != nil || failed != 0 || created != 2*len(registries.SeedMirrors) {
		t.Fatalf("backfill: created %d, failed %d, err %v", created, failed, err)
	}
	created, _, err = registries.BackfillSeedMirrors(ctx, scopedBackfill{e.store, ids})
	if err != nil || created != 0 {
		t.Fatalf("second backfill: created %d, err %v", created, err)
	}
}

func TestListSeedCandidateTenants(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	want := e.tenant(t)

	var seen bool
	after := ""
	for {
		ids, err := e.store.ListSeedCandidateTenants(ctx, after, 50)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range ids {
			if id == want {
				seen = true
			}
			if id <= after {
				t.Fatalf("ids not ascending: %s after %s", id, after)
			}
		}
		if len(ids) < 50 {
			break
		}
		after = ids[len(ids)-1]
	}
	if !seen {
		t.Fatal("new tenant not listed")
	}
}
