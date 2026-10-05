package memstore_test

import (
	"testing"

	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// memstore models only the store behaviours; it has no presigned URLs.
func TestConformance(t *testing.T) {
	storagetest.RunConformance(t, storagetest.Backend{
		Name:     "memstore",
		NewStore: func(*testing.T) storage.Store { return memstore.New() },
	})
}

// PresignStore mints URLs for a host that does not exist, so only the
// presign metadata checks apply.
func TestConformance_PresignStore(t *testing.T) {
	storagetest.RunConformance(t, storagetest.Backend{
		Name:     "presign-store",
		NewStore: func(*testing.T) storage.Store { return storagetest.NewPresignStore() },
	})
}
