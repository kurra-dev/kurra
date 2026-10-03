package gc_test

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/ociregistry/gc"
	"github.com/kurra-dev/kurra/internal/ociregistry/memory"
	"github.com/kurra-dev/kurra/internal/ociregistry/pgtest"
	ocipg "github.com/kurra-dev/kurra/internal/ociregistry/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// onlyRegistry lists one registry, so a run in the shared database leaves
// every other tenant's registries alone.
type onlyRegistry struct{ reg registries.Registry }

func (o onlyRegistry) HostedRegistries(_ context.Context, after string, _ int) ([]registries.Registry, error) {
	if after != "" {
		return nil, nil
	}
	return []registries.Registry{o.reg}, nil
}

func TestRunOverPostgres(t *testing.T) {
	f := pgtest.New(t)
	ctx := context.Background()
	store := ocipg.New(f.DB)
	reg, err := registriespg.New(f.DB, "oci.test").Get(ctx, f.A.TenantID, f.A.RegistryID)
	if err != nil {
		t.Fatal(err)
	}
	w := &world{meta: memory.New(), bucket: memstore.New(), clock: time.Now().UTC()}
	engine := func() *ociregistry.Engine {
		e, err := ociregistry.New(ociregistry.Config{
			TenantID: reg.TenantID, RegistryID: reg.ID, Meta: store, Blobs: ociregistry.NewBlobStore(w.bucket),
			Now: func() time.Time { return w.clock },
		})
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	e := engine()
	keep := w.push(t, e, "app", "v1", "keep")
	gone := w.push(t, e, "app", "v2", "gone")
	orphan := []byte("orphan")
	if _, err := e.PutBlob(ctx, "app", sum(orphan), bytes.NewReader(orphan)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.RemoveManifests(ctx, "app", gone, "user-1", ""); err != nil {
		t.Fatal(err)
	}

	aud := &auditSpy{}
	job := &gc.Job{
		Registries: onlyRegistry{reg}, Meta: store,
		Content: func(context.Context, string) (storage.Store, error) { return w.bucket, nil },
		Auditor: aud,
		Now:     func() time.Time { return w.clock },
	}
	res, err := job.Run(ctx)
	if err != nil || len(res.Purged) != 0 || res.Blobs != 0 {
		t.Fatalf("run inside the retention and grace periods = %+v, %v", res, err)
	}

	w.clock = w.clock.Add(31 * 24 * time.Hour)
	res, err = job.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Purged) != 1 || res.Purged[0].Digest != gone || res.Blobs != 3 || res.Objects != 4 {
		t.Fatalf("run after the periods = %+v, want the removed image purged and its manifest, config, layer and the orphan deleted", res)
	}
	if w.bucket.Len() != 3 {
		t.Fatalf("%d objects left, want the live image's 3", w.bucket.Len())
	}
	if _, err := engine().StatManifest(ctx, "app", keep); err != nil {
		t.Fatalf("the live image: %v", err)
	}
	if keys, _ := store.PendingDeletes(ctx, f.A, 10); len(keys) != 0 {
		t.Fatalf("queued deletes = %v", keys)
	}
	if len(aud.events) != 1 {
		t.Fatalf("audit events = %+v", aud.events)
	}
	// The digest stays refused for good.
	if err := e.RestoreManifest(ctx, "app", gone, 30); err == nil {
		t.Fatal("a purged image was restored")
	}
}
