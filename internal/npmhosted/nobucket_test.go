package npmhosted_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/storage"
)

// noBucketResolver is a BYOB deployment where the tenant never set up a
// bucket.
type noBucketResolver struct{}

func (noBucketResolver) ResolveStore(context.Context, string) (storage.Store, bool, error) {
	return nil, false, nil
}

// No bucket is a clear, non-retriable 424, not a bare 502 that
// npm retries for ~70 s (it retries only 408/420/429/>=500).
func TestNpmPublish_NoBucket_Returns424WithMessage(t *testing.T) {
	deps, _ := newNpmPublishTestDeps(t)
	deps.Gateway.Buckets = noBucketResolver{}
	router := api.NewRouter(deps)

	rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "cg_test", buildNpmPublishBody("left-pad", "1.0.0", "v1"))
	if rec.Code != http.StatusFailedDependency || !strings.Contains(rec.Body.String(), "no storage bucket configured") {
		t.Fatalf("publish without a bucket: status = %d, body = %q, want 424 naming the missing bucket", rec.Code, rec.Body.String())
	}
}
