package mavenhosted_test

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

func TestMavenDeploy_NoBucket_Returns424WithMessage(t *testing.T) {
	deps, _ := newMavenHostedTestDeps(t, true)
	deps.Gateway.Buckets = noBucketResolver{}
	router := api.NewRouter(deps)

	rec := doMavenRequest(router, http.MethodPut, "/maven/com/acme/foo/1.0.0/foo-1.0.0.jar", "cg_test", []byte("jar"))
	if rec.Code != http.StatusFailedDependency || !strings.Contains(rec.Body.String(), "no storage bucket configured") {
		t.Fatalf("deploy without a bucket: status = %d, body = %q, want 424 naming the missing bucket", rec.Code, rec.Body.String())
	}
}
