package postgres_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/ociregistry/pgtest"
	ocipg "github.com/kurra-dev/kurra/internal/ociregistry/postgres"
	"github.com/kurra-dev/kurra/internal/reservations"
)

func TestFindHostedRepoAndRepoPurged(t *testing.T) {
	f := pgtest.New(t)
	other := pgtest.New(t) // another organization
	ctx := context.Background()
	store := ocipg.New(f.DB)

	push := func(s ociregistry.Scope, repo string) ociregistry.Manifest {
		layer, err := store.RecordBlob(ctx, s, repo, ociregistry.Blob{Digest: fmt.Sprintf("sha256:%064x", 1), Size: 3, StorageKey: "k-" + s.RegistryID})
		if err != nil {
			t.Fatalf("RecordBlob: %v", err)
		}
		m := ociregistry.Manifest{
			Digest: fmt.Sprintf("sha256:%064x", 2), MediaType: ociregistry.MediaTypeOCIManifest, Size: 10, StorageKey: "m-" + s.RegistryID + repo,
			Refs: []ociregistry.Ref{{Kind: ociregistry.RefLayer, Digest: layer.Digest}},
		}
		if _, err := store.PutManifest(ctx, s, repo, m, "v1"); err != nil {
			t.Fatalf("PutManifest: %v", err)
		}
		return m
	}
	m := push(f.B, "shared/app")
	push(other.B, "shared/app")
	// A repository created by a blob upload alone holds no image.
	if _, err := store.RecordBlob(ctx, f.B, "blobonly/app", ociregistry.Blob{Digest: fmt.Sprintf("sha256:%064x", 3), Size: 3, StorageKey: "k3"}); err != nil {
		t.Fatalf("RecordBlob: %v", err)
	}

	shared := []string{"shared", "shared/*"}
	org := reservations.ScopeOrganization
	found, ok, err := store.FindHostedRepo(ctx, org, f.A.TenantID, shared, f.A.RegistryID)
	if err != nil || !ok || found.Name != "shared/app" || found.RegistryID != f.B.RegistryID || found.TenantID != f.B.TenantID {
		t.Fatalf("FindHostedRepo = %+v, %v, %v", found, ok, err)
	}
	// A tenant-scoped search finds the tenant's own other registry.
	if got, ok, err := store.FindHostedRepo(ctx, reservations.ScopeTenant, f.A.TenantID, shared, f.A.RegistryID); err != nil || !ok || got.TenantID != f.A.TenantID {
		t.Fatalf("a tenant-scoped search missed the tenant's own repository: %+v, %v, %v", got, ok, err)
	}
	for name, globs := range map[string][]string{
		"a prefix of another segment":   {"share", "share/*"},
		"a repository without an image": {"blobonly", "blobonly/*"},
		"no globs":                      nil,
	} {
		if _, ok, err := store.FindHostedRepo(ctx, org, f.A.TenantID, globs, f.A.RegistryID); err != nil || ok {
			t.Errorf("%s: found = %v, %v", name, ok, err)
		}
	}
	// The registry's own repositories are not in the way.
	if _, ok, err := store.FindHostedRepo(ctx, org, f.A.TenantID, shared, f.B.RegistryID); err != nil || ok {
		t.Errorf("excluding the holder: found = %v, %v", ok, err)
	}
	// Wildcard characters of the pattern language only.
	if _, ok, err := store.FindHostedRepo(ctx, org, f.A.TenantID, []string{"shared_app"}, ""); err != nil || ok {
		t.Errorf("an underscore matched as a wildcard: %v, %v", ok, err)
	}
	// Another organization's repositories are invisible, and so are ours to it.
	found, ok, err = store.FindHostedRepo(ctx, org, other.A.TenantID, shared, other.A.RegistryID)
	if err != nil || !ok || found.TenantID != other.B.TenantID {
		t.Fatalf("other organization sees %+v, %v, %v; want only its own", found, ok, err)
	}

	if purged, err := store.RepoPurged(ctx, f.A.TenantID, "shared/app"); err != nil || purged {
		t.Fatalf("RepoPurged with an image = %v, %v", purged, err)
	}
	if err := store.RemoveManifest(ctx, f.B, "shared/app", m.Digest, ociregistry.Removal{By: "admin", Now: time.Now().UTC()}); err != nil {
		t.Fatalf("RemoveManifest: %v", err)
	}
	if purged, _ := store.RepoPurged(ctx, f.A.TenantID, "shared/app"); purged {
		t.Fatal("a removed image counted as purged")
	}
	if _, ok, _ := store.FindHostedRepo(ctx, org, f.A.TenantID, shared, f.A.RegistryID); !ok {
		t.Fatal("a removed image no longer holds its repository")
	}
	if err := store.PurgeManifest(ctx, f.B, "shared/app", m.Digest); err != nil {
		t.Fatalf("PurgeManifest: %v", err)
	}
	if purged, err := store.RepoPurged(ctx, f.A.TenantID, "shared/app"); err != nil || !purged {
		t.Fatalf("RepoPurged after the purge = %v, %v", purged, err)
	}
	if _, ok, _ := store.FindHostedRepo(ctx, org, f.A.TenantID, shared, f.A.RegistryID); ok {
		t.Fatal("a purged repository still holds its name")
	}
	// Tenant scoped: the other tenant's image of the same name is not ours.
	if purged, _ := store.RepoPurged(ctx, other.A.TenantID, "shared/app"); purged {
		t.Fatal("the other tenant's image was counted as purged")
	}
}
