package cache

import (
	"context"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// noStatStore is a store that cannot report an object's metadata.
type noStatStore struct{ storage.Store }

// A filled miss is given the stored object's modification time only when the
// stored object is the one committed.
func TestCommittedLastModified(t *testing.T) {
	ctx := context.Background()
	store := memstore.New()
	if _, err := store.Put(ctx, "k", strings.NewReader("bytes")); err != nil {
		t.Fatal(err)
	}
	stat, err := store.Stat(ctx, "k")
	if err != nil {
		t.Fatal(err)
	}

	if got := committedLastModified(ctx, store, "k", storage.ObjectInfo{ETag: stat.ETag}); !got.Equal(stat.LastModified) {
		t.Fatalf("the committed object: %v, want %v", got, stat.LastModified)
	}
	if got := committedLastModified(ctx, store, "k", storage.ObjectInfo{}); !got.Equal(stat.LastModified) {
		t.Fatalf("a commit with no ETag: %v, want %v", got, stat.LastModified)
	}
	if got := committedLastModified(ctx, store, "k", storage.ObjectInfo{ETag: `"another"`}); !got.IsZero() {
		t.Fatalf("another object at the key: %v, want none", got)
	}
	if got := committedLastModified(ctx, store, "missing", storage.ObjectInfo{}); !got.IsZero() {
		t.Fatalf("no object: %v, want none", got)
	}
	if got := committedLastModified(ctx, noStatStore{store}, "k", storage.ObjectInfo{}); !got.IsZero() {
		t.Fatalf("a store that cannot say: %v, want none", got)
	}
}
