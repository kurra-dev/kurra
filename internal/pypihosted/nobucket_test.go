package pypihosted_test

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

// Reuse the mirror's 424 with a body naming the missing bucket.
func TestUpload_NoBucket_Returns424WithMessage(t *testing.T) {
	e := newEnv(t)
	e.deps.Gateway.Buckets = noBucketResolver{}

	rec := upload(t, e.router(), uploadSpec{})
	if rec.Code != http.StatusFailedDependency || !strings.Contains(rec.Body.String(), "no storage bucket configured") {
		t.Fatalf("upload without a bucket: status = %d, body = %q, want 424 naming the missing bucket", rec.Code, rec.Body.String())
	}
}
