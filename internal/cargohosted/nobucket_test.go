package cargohosted_test

import (
	"context"
	"encoding/json"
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

// Cargo renders errors as {"errors":[{"detail":...}]}; cargo prints detail.
func TestCargoPublish_NoBucket_Returns424WithCargoErrorBody(t *testing.T) {
	deps := newCargoPublishTestDeps(t, true)
	deps.Gateway.Buckets = noBucketResolver{}
	router := api.NewRouter(deps)

	body := buildPublishBody(t, map[string]any{"name": "left-pad", "vers": "1.0.0"}, []byte("v1"))
	rec := doCargoRequest(router, http.MethodPut, "/cargo/api/v1/crates/new", "cg_test", body)
	var errDoc struct {
		Errors []struct {
			Detail string `json:"detail"`
		} `json:"errors"`
	}
	if rec.Code != http.StatusFailedDependency || json.Unmarshal(rec.Body.Bytes(), &errDoc) != nil ||
		len(errDoc.Errors) != 1 || !strings.Contains(errDoc.Errors[0].Detail, "no storage bucket configured") {
		t.Fatalf("publish without a bucket: status = %d, body = %q, want 424 with a cargo error naming the missing bucket", rec.Code, rec.Body.String())
	}
}
