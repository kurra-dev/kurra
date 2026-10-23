package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/ociregistry/pgtest"
	ocipg "github.com/kurra-dev/kurra/internal/ociregistry/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tombstones"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

func digestN(n int) string { return fmt.Sprintf("sha256:%064x", n) }

// A sweep that runs while images are pushed must never delete a blob link a
// committed manifest names. With every link old enough to be swept, a push
// whose layer link was swept before the manifest was written is refused, but
// once a manifest is committed its layers stay.
func TestSweepNeverTakesLayersOfACommittedManifest(t *testing.T) {
	f := pgtest.New(t)
	store := ocipg.New(f.DB)
	ctx := context.Background()
	future := time.Now().UTC().Add(time.Hour)

	stop := make(chan struct{})
	var sweepErr error
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			if _, err := store.SweepBlobs(ctx, f.A, future, 50); err != nil {
				sweepErr = err
				return
			}
		}
	}()

	committed := 0
	for i := 0; i < 60; i++ {
		layer := ociregistry.Blob{Digest: digestN(1000 + i), Size: 3, StorageKey: fmt.Sprintf("blob-%d", i)}
		if _, err := store.RecordBlob(ctx, f.A, "app", layer); err != nil {
			t.Fatalf("RecordBlob: %v", err)
		}
		m := ociregistry.Manifest{
			Digest: digestN(2000 + i), MediaType: ociregistry.MediaTypeOCIManifest, Size: 10, StorageKey: fmt.Sprintf("manifest-%d", i),
			Refs: []ociregistry.Ref{{Kind: ociregistry.RefLayer, Digest: layer.Digest}},
		}
		_, err := store.PutManifest(ctx, f.A, "app", m, "")
		var missing *ociregistry.MissingRefError
		switch {
		case err == nil:
			committed++
			if _, err := store.FindBlob(ctx, f.A, "app", layer.Digest); err != nil {
				t.Fatalf("layer of the committed manifest %d was swept: %v", i, err)
			}
		case errors.As(err, &missing):
			// The sweep took the unreferenced link before the manifest was written.
		default:
			t.Fatalf("PutManifest: %v", err)
		}
	}
	close(stop)
	wg.Wait()
	if sweepErr != nil {
		t.Fatalf("SweepBlobs failed while pushes ran: %v", sweepErr)
	}
	t.Logf("%d of 60 pushes committed against a sweep that treated every link as old", committed)

	// Every committed manifest still has its layer.
	list, err := store.ListManifests(ctx, f.A, "app", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != committed {
		t.Fatalf("%d manifests, want %d", len(list), committed)
	}
}

// A removal that races pushes of the same digest ends consistent: a tag is
// served only while its manifest is.
func TestRemoveRacingPushesLeavesNoTagOnARemovedManifest(t *testing.T) {
	f := pgtest.New(t)
	store := ocipg.New(f.DB)
	ctx := context.Background()
	for i := 0; i < 20; i++ {
		m := ociregistry.Manifest{Digest: digestN(100 + i), MediaType: ociregistry.MediaTypeOCIManifest, Size: 10, StorageKey: fmt.Sprintf("m-%d", i)}
		if _, err := store.PutManifest(ctx, f.A, "app", m, "base"); err != nil {
			t.Fatal(err)
		}
		tag := fmt.Sprintf("t%d", i)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			if err := store.RemoveManifest(ctx, f.A, "app", m.Digest, ociregistry.Removal{By: "a", Reason: "r", Now: time.Now().UTC()}); err != nil {
				t.Errorf("RemoveManifest: %v", err)
			}
		}()
		go func() {
			defer wg.Done()
			var removed *ociregistry.ManifestRemovedError
			if _, err := store.PutManifest(ctx, f.A, "app", m, tag); err != nil && !errors.As(err, &removed) {
				t.Errorf("PutManifest: %v", err)
			}
		}()
		wg.Wait()
		_, tagErr := store.FindTag(ctx, f.A, "app", tag)
		_, manErr := store.FindManifest(ctx, f.A, "app", m.Digest)
		if manErr == nil || !errors.Is(manErr, ociregistry.ErrNotFound) {
			t.Fatalf("manifest %d is served after its removal: %v", i, manErr)
		}
		if tagErr == nil {
			t.Fatalf("tag %s is served for a removed manifest", tag)
		}
	}
}

// The tombstones of removed and purged digests are the registry's, in the
// shared tombstone table, under the repository name and the digest.
func TestRemovalWritesDigestTombstones(t *testing.T) {
	f := pgtest.New(t)
	store := ocipg.New(f.DB)
	tombs := tombstonespg.New(f.DB)
	ctx := context.Background()
	m := ociregistry.Manifest{Digest: digestN(1), MediaType: ociregistry.MediaTypeOCIManifest, Size: 10, StorageKey: "m"}
	if _, err := store.PutManifest(ctx, f.A, "team/app", m, "v1"); err != nil {
		t.Fatal(err)
	}
	cleanup := ociregistry.Manifest{Digest: digestN(2), MediaType: ociregistry.MediaTypeOCIManifest, Size: 10, StorageKey: "c"}
	if _, err := store.PutManifest(ctx, f.A, "team/app", cleanup, ""); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := store.RemoveManifest(ctx, f.A, "team/app", m.Digest, ociregistry.Removal{By: "user-1", Reason: "bad image", Now: now}); err != nil {
		t.Fatal(err)
	}
	if err := store.RemoveManifest(ctx, f.A, "team/app", cleanup.Digest, ociregistry.Removal{By: "system", Now: now, Cleanup: true}); err != nil {
		t.Fatal(err)
	}

	page, err := tombs.List(ctx, f.A.TenantID, f.A.RegistryID, tombstones.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Records) != 1 {
		t.Fatalf("tombstones = %+v, want one (the cleanup wrote none)", page.Records)
	}
	rec := page.Records[0]
	if rec.NameKey != "team/app" || rec.VersionKey != m.Digest || rec.Kind != tombstones.KindRemoved || rec.Reason != "bad image" || rec.CreatedBy != "user-1" {
		t.Fatalf("tombstone = %+v", rec)
	}
	if err := store.PurgeManifest(ctx, f.A, "team/app", m.Digest); err != nil {
		t.Fatal(err)
	}
	if err := store.PurgeManifest(ctx, f.A, "team/app", cleanup.Digest); err != nil {
		t.Fatal(err)
	}
	page, err = tombs.List(ctx, f.A.TenantID, f.A.RegistryID, tombstones.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Records) != 1 || page.Records[0].Kind != tombstones.KindPurged {
		t.Fatalf("tombstones after the purge = %+v, want one purged", page.Records)
	}
	// The other registry of the tenant has none.
	if page, _ := tombs.List(ctx, f.B.TenantID, f.B.RegistryID, tombstones.Filter{}); len(page.Records) != 0 {
		t.Fatalf("tombstones of another registry = %+v", page.Records)
	}
}

// Deleting a registry's rows takes the queue of objects to delete with them
// and leaves the permanent tombstones.
func TestDeleteRegistryRowsKeepsTombstones(t *testing.T) {
	f := pgtest.New(t)
	store := ocipg.New(f.DB)
	tombs := tombstonespg.New(f.DB)
	ctx := context.Background()
	m := ociregistry.Manifest{Digest: digestN(1), MediaType: ociregistry.MediaTypeOCIManifest, Size: 10, StorageKey: "m"}
	if _, err := store.PutManifest(ctx, f.A, "app", m, "v1"); err != nil {
		t.Fatal(err)
	}
	if err := store.RemoveManifest(ctx, f.A, "app", m.Digest, ociregistry.Removal{By: "a", Now: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if err := store.PurgeManifest(ctx, f.A, "app", m.Digest); err != nil {
		t.Fatal(err)
	}
	if keys, _ := store.PendingDeletes(ctx, f.A, 10); len(keys) != 1 {
		t.Fatalf("queued objects = %v", keys)
	}
	if err := store.DeleteRegistryRows(ctx, f.A.TenantID, f.A.RegistryID); err != nil {
		t.Fatal(err)
	}
	if keys, _ := store.PendingDeletes(ctx, f.A, 10); len(keys) != 0 {
		t.Fatalf("queued objects after deleting the rows = %v", keys)
	}
	page, err := tombs.List(ctx, f.A.TenantID, f.A.RegistryID, tombstones.Filter{})
	if err != nil || len(page.Records) != 1 {
		t.Fatalf("tombstones after deleting the rows = %+v, %v", page.Records, err)
	}
}

func TestHostedRegistriesListsActiveHostedDockerRegistries(t *testing.T) {
	f := pgtest.New(t)
	store := ocipg.New(f.DB)
	ctx := context.Background()
	var found []registries.Registry
	after := ""
	for {
		page, err := store.HostedRegistries(ctx, after, 50)
		if err != nil {
			t.Fatal(err)
		}
		found = append(found, page...)
		if len(page) < 50 {
			break
		}
		after = page[len(page)-1].ID
	}
	have := map[string]registries.Registry{}
	for _, r := range found {
		have[r.ID] = r
	}
	for _, s := range []ociregistry.Scope{f.A, f.B} {
		r, ok := have[s.RegistryID]
		if !ok || r.TenantID != s.TenantID || r.RetentionDays != registries.DefaultRetentionDays || r.Ecosystem != ecosystem.Docker || r.Kind != registries.KindHosted {
			t.Fatalf("registry %s = %+v, listed = %v", s.RegistryID, r, ok)
		}
	}
}
