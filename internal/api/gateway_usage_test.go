package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/usage"
)

// ctxCheckingUsage fails a record whose context has ended, as a database
// write on it would.
type ctxCheckingUsage struct {
	fakeOCIUsageStore
}

func (u *ctxCheckingUsage) RecordRequest(ctx context.Context, tenantID, ecosystem string, bytes int64, hit bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return u.fakeOCIUsageStore.RecordRequest(ctx, tenantID, ecosystem, bytes, hit)
}

var _ usage.Store = (*ctxCheckingUsage)(nil)

// A client that hangs up right after the last byte still had the transfer, so
// it is metered.
func TestStreamFetched_MetersAfterTheClientHangsUp(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rec := httptest.NewRecorder()
	c := newTestContext(rec, httptest.NewRequest(http.MethodGet, "/x", nil).WithContext(ctx))
	meter := &ctxCheckingUsage{}

	streamFetched(c, Deps{Usage: meter}, auth.Principal{TenantID: "t1"}, registry.Artifact{Ecosystem: "npm"}, strings.NewReader("tarball"), cache.Delivery{Hit: true})

	if len(meter.sizes) != 1 || meter.sizes[0] != int64(len("tarball")) {
		t.Fatalf("metered %v, want one record of %d bytes", meter.sizes, len("tarball"))
	}
}
