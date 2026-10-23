package cache

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// TestGatewayFetch_RateLimitIsolatesTenants checks that one tenant
// exhausting its upstream budget doesn't make another tenant wait on the
// same upstream.
func TestGatewayFetch_RateLimitIsolatesTenants(t *testing.T) {
	adapter := &fakeAdapter{name: "npm", body: "x"}
	reg := registry.NewManager()
	reg.Register(adapter)
	gw := New(reg, storagetest.Shared{Store: memstore.New()}, WithUpstreamRateLimit(1, 2)) // 1/s, burst 2 per tenant

	a := auth.Principal{TenantID: "tenant-a"}
	for _, name := range []string{"a1", "a2"} {
		art := registry.Artifact{Ecosystem: "npm", Name: name, Version: "1.0.0", Path: name + ".tgz"}
		if _, _, err := gw.FetchWithAdapter(context.Background(), a, art, adapter); err != nil {
			t.Fatalf("tenant a fetch %s: %v", name, err)
		}
	}

	start := time.Now()
	b := auth.Principal{TenantID: "tenant-b"}
	art := registry.Artifact{Ecosystem: "npm", Name: "b1", Version: "1.0.0", Path: "b1.tgz"}
	if _, _, err := gw.FetchWithAdapter(context.Background(), b, art, adapter); err != nil {
		t.Fatalf("tenant b fetch: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("tenant b waited %v behind tenant a's spent budget", elapsed)
	}
}

// TestUpstreamLimiter_GlobalCeilingCapsAllTenants checks the per-upstream
// ceiling still bounds the sum across tenants.
func TestUpstreamLimiter_GlobalCeilingCapsAllTenants(t *testing.T) {
	l := newUpstreamLimiter(1, 1)
	ctx := context.Background()

	for i := 0; i < int(globalCeilingFactor); i++ {
		if err := l.Wait(ctx, "tenant-"+strconv.Itoa(i), "registry.example"); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	if err := l.Wait(ctx, "tenant-extra", "registry.example"); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed < 100*time.Millisecond {
		t.Fatalf("fresh tenant passed the spent global ceiling in %v", elapsed)
	}
}
