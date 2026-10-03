package nugethosted_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/storage"
)

type noBucketResolver struct{}

func (noBucketResolver) ResolveStore(context.Context, string) (storage.Store, bool, error) {
	return nil, false, nil
}

func TestNuGetPush_NoBucket_Returns424WithMessage(t *testing.T) {
	deps := newNuGetPublishTestDeps(t, true)
	deps.Gateway.Buckets = noBucketResolver{}
	router := api.NewRouter(deps)

	rec := doPushRequest(t, router, "cg_test", buildNupkg(t, "Acme.Widgets", "1.0.0"))
	if rec.Code != http.StatusFailedDependency || !strings.Contains(rec.Body.String(), "no storage bucket configured") {
		t.Fatalf("push without a bucket: status = %d, body = %q, want 424 naming the missing bucket", rec.Code, rec.Body.String())
	}
}
