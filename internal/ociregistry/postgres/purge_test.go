package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/ociregistry/pgtest"
	ocipg "github.com/kurra-dev/kurra/internal/ociregistry/postgres"
)

func TestDeleteRegistryRowsKeepsOtherRegistries(t *testing.T) {
	f := pgtest.New(t)
	ctx := context.Background()
	store := ocipg.New(f.DB)

	push := func(s ociregistry.Scope) ociregistry.Manifest {
		layer, err := store.RecordBlob(ctx, s, "app", ociregistry.Blob{Digest: fmt.Sprintf("sha256:%064x", 1), Size: 3, StorageKey: "k-" + s.RegistryID})
		if err != nil {
			t.Fatalf("RecordBlob: %v", err)
		}
		m := ociregistry.Manifest{
			Digest: fmt.Sprintf("sha256:%064x", 2), MediaType: ociregistry.MediaTypeOCIManifest, Size: 10, StorageKey: "m-" + s.RegistryID,
			Refs: []ociregistry.Ref{{Kind: ociregistry.RefLayer, Digest: layer.Digest}},
		}
		if _, err := store.PutManifest(ctx, s, "app", m, "v1"); err != nil {
			t.Fatalf("PutManifest: %v", err)
		}
		now := time.Now().UTC()
		if err := store.CreateUpload(ctx, s, ociregistry.Upload{ID: uuid.NewString(), Repo: "app", CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(time.Hour)}); err != nil {
			t.Fatalf("CreateUpload: %v", err)
		}
		return m
	}
	push(f.A)
	push(f.B)

	if err := store.DeleteRegistryRows(ctx, f.A.TenantID, f.A.RegistryID); err != nil {
		t.Fatalf("DeleteRegistryRows: %v", err)
	}
	if err := store.DeleteRegistryRows(ctx, f.A.TenantID, f.A.RegistryID); err != nil {
		t.Fatalf("second DeleteRegistryRows: %v", err)
	}

	if ok, _ := store.RepoExists(ctx, f.A, "app"); ok {
		t.Error("the purged registry still has a repository")
	}
	if _, err := store.FindTag(ctx, f.A, "app", "v1"); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Errorf("tag of the purged registry: %v", err)
	}
	if _, err := store.FindTag(ctx, f.B, "app", "v1"); err != nil {
		t.Errorf("the other registry lost its tag: %v", err)
	}
	if ok, _ := store.RepoExists(ctx, f.B, "app"); !ok {
		t.Error("the other registry lost its repository")
	}
}
