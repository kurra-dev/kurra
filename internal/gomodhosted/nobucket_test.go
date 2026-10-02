package gomodhosted_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/storage"
)

type noBucketResolver struct{}

func (noBucketResolver) ResolveStore(context.Context, string) (storage.Store, bool, error) {
	return nil, false, nil
}

// The admin upload route renders the shared error envelope, and a tenant with
// no bucket leaves no claim behind.
func TestUpload_NoBucket_Returns424WithMessage(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.gateway.Buckets = noBucketResolver{}
		router := e.router()

		rec := e.upload(t, router, e.hosted, testModule, "v1.0.0", buildModuleZip(t, testModule, "v1.0.0"))
		if rec.Code != http.StatusFailedDependency || !strings.Contains(rec.Body.String(), "no storage bucket configured") {
			t.Fatalf("upload without a bucket: status = %d, body = %q, want 424 naming the missing bucket", rec.Code, rec.Body.String())
		}
		requireStatus(t, get(router, goPath(hostedSlug, testModule+"/@v/list")), http.StatusNotFound)
	})
}
