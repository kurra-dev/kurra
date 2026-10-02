package rubygemshosted_test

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

func TestPush_NoBucket_Returns424WithMessage(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.gateway.Buckets = noBucketResolver{}
		router := e.router()

		rec := push(router, hostedURL, fixture(t))
		if rec.Code != http.StatusFailedDependency || !strings.Contains(rec.Body.String(), "no storage bucket configured") {
			t.Fatalf("push without a bucket: status = %d, body = %q, want 424 naming the missing bucket", rec.Code, rec.Body.String())
		}
		// The failed push left no claim behind.
		requireStatus(t, get(router, hostedURL+"/info/kurra-test"), http.StatusNotFound)
	})
}
