package cargohosted_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

type noBucketResolver struct{}

func (noBucketResolver) ResolveStore(context.Context, string) (storage.Store, bool, error) {
	return nil, false, nil
}

// Cargo renders errors as {"errors":[{"detail":...}]}; cargo prints detail.
func TestPublish_NoBucket_Returns424WithCargoErrorBody(t *testing.T) {
	e := newEnv(t)
	e.gateway.Buckets = noBucketResolver{}
	router := e.router()

	rec := publish(t, router, publishSpec{meta: meta("left-pad", "1.0.0")})
	if detail := requireCargoError(t, rec, http.StatusFailedDependency); !strings.Contains(detail, "no storage configured") {
		t.Fatalf("detail = %q, want it to name the missing bucket", detail)
	}
	// The failed publish left no claim behind: a retry is not a duplicate.
	e.gateway.Buckets = storagetest.Shared{Store: e.blobs}
	mustPublish(t, router, publishSpec{meta: meta("left-pad", "1.0.0")})
}
