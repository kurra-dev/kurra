package postgres_test

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/registry"
)

// A removed registry's files leave the listings and lookups the console's
// package browser, detail page and download use, and come back unchanged
// when the registry is restored.
func TestRemovedRegistryFilesAreHidden(t *testing.T) {
	store, orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()
	database, err := db.Connect(ctx, os.Getenv("KURRA_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	regs := registriespg.New(database, "catalog.test")
	tenantID := newTenant(t, orgStore, tenancyStore)

	newMirror := func(slug string) registries.Registry {
		t.Helper()
		r, err := regs.Create(ctx, registries.Registry{
			TenantID: tenantID, Ecosystem: ecosystem.Docker, Kind: registries.KindMirror,
			Slug: uniqueSlug(slug), DisplayName: slug, UpstreamURL: "https://upstream.example.com",
		})
		if err != nil {
			t.Fatalf("create %s: %v", slug, err)
		}
		return r
	}
	removed, live := newMirror("removed"), newMirror("live")

	cache := func(prefix, name string) string {
		t.Helper()
		art := registry.Artifact{Ecosystem: "docker", Name: name, Version: "1.0", Path: "manifest.json"}
		key := prefix + "/docker/" + name
		if err := store.RecordCache(ctx, tenantID, key, art, 1, "sha256", "", ""); err != nil {
			t.Fatalf("RecordCache %s: %v", key, err)
		}
		return key
	}
	removedKey := cache(removed.ID, "jq")
	cache(removed.ID, "shared")
	liveShared := cache(live.ID, "shared")
	cache(live.ID, "curl")
	cache(tenantID, "unattributed")

	check := func(when string, wantJQ bool) {
		t.Helper()
		want := []string{"curl", "shared", "unattributed"}
		if wantJQ {
			want = []string{"curl", "jq", "shared", "unattributed"}
		}

		pkgs, err := store.ListPackages(ctx, tenantID, catalog.ListFilter{})
		if err != nil {
			t.Fatalf("%s: ListPackages: %v", when, err)
		}
		var got []string
		for _, p := range pkgs.Records {
			got = append(got, p.Name)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: ListPackages = %v, want %v", when, got, want)
		}

		rows, err := store.List(ctx, tenantID, catalog.ListFilter{})
		if err != nil {
			t.Fatalf("%s: List: %v", when, err)
		}
		got = got[:0]
		for _, r := range rows.Records {
			if !slices.Contains(got, r.Name) {
				got = append(got, r.Name)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: List = %v, want %v", when, got, want)
		}

		versions, err := store.ListVersions(ctx, tenantID, "docker", "jq", catalog.ListFilter{})
		if err != nil {
			t.Fatalf("%s: ListVersions: %v", when, err)
		}
		if got := len(versions.Records) == 1; got != wantJQ {
			t.Errorf("%s: ListVersions(jq) = %d rows, want listed %v", when, len(versions.Records), wantJQ)
		}

		_, err = store.Get(ctx, tenantID, "docker", "jq", "1.0", "manifest.json")
		if wantJQ != (err == nil) {
			t.Errorf("%s: Get(jq) err = %v, want found %v", when, err, wantJQ)
		}
		_, err = store.GetByKey(ctx, tenantID, removedKey)
		if wantJQ != (err == nil) {
			t.Errorf("%s: GetByKey(jq) err = %v, want found %v", when, err, wantJQ)
		}

		// While both mirrors are live the shared file is ambiguous; once one
		// is removed it is the other's.
		rec, err := store.Get(ctx, tenantID, "docker", "shared", "1.0", "manifest.json")
		switch {
		case wantJQ && !errors.Is(err, catalog.ErrAmbiguous):
			t.Errorf("%s: Get(shared) = %+v, %v, want ErrAmbiguous", when, rec, err)
		case !wantJQ && (err != nil || rec.StorageKey != liveShared):
			t.Errorf("%s: Get(shared) = %q, %v, want %q", when, rec.StorageKey, err, liveShared)
		}
	}

	check("live", true)
	if _, err := regs.Remove(ctx, tenantID, removed.ID); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	check("removed", false)
	if _, err := regs.Restore(ctx, tenantID, removed.ID, time.Now()); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	check("restored", true)
}
