package cache

import (
	"context"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/catalog/catalogtest"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// Deleting an object takes its catalog row with it, so the catalog never
// lists content that is gone, and leaves the rows of other objects.
func TestDeleteDirect_ForgetsTheCatalogRow(t *testing.T) {
	ctx := context.Background()
	store := memstore.New()
	gw := New(storagetest.Shared{Store: store})
	cat := &catalogtest.Store{}
	gw.Catalog = cat
	principal := auth.Principal{TenantID: "t1"}

	gone := registry.Artifact{Ecosystem: "npm-published", Name: "a", Path: "a-1.tgz", StorageKey: "reg/npm/a-1.tgz"}
	kept := registry.Artifact{Ecosystem: "npm-published", Name: "a", Path: "a-2.tgz", StorageKey: "reg/npm/a-2.tgz"}
	for _, art := range []registry.Artifact{gone, kept} {
		if err := gw.PutBlob(ctx, principal, art, strings.NewReader("x"), BlobInfo{Size: 1, SHA256: strings.Repeat("a", 64)}); err != nil {
			t.Fatal(err)
		}
	}
	if got := cat.Listed(); len(got) != 2 {
		t.Fatalf("catalog = %q, want both files", got)
	}

	if err := gw.DeleteDirect(ctx, principal, gone); err != nil {
		t.Fatal(err)
	}
	if got := cat.Listed(); len(got) != 1 || got[0] != "a@ a-2.tgz" {
		t.Fatalf("catalog after the delete = %q, want only a-2.tgz", got)
	}
	if ok, _ := store.Exists(ctx, gone.StorageKey); ok {
		t.Fatal("the object is still stored")
	}
}
