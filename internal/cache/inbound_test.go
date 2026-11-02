package cache

import (
	"context"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/safego"
)

// A coalesced fill runs on its own goroutine with the context values of the
// request that started it, so the client address standing for a principal
// that names nobody reaches the fill's upstream call.
func TestGoDetached_KeepsTheClientAddress(t *testing.T) {
	ctx, cancel := context.WithCancel(auth.WithClientAddress(context.Background(), "192.0.2.5"))
	got := make(chan string, 1)
	goDetached(safego.NewGroup(nil, nil), "test", context.Background(), ctx, func(ctx context.Context) {
		got <- auth.PrincipalKey(ctx, auth.Principal{TenantID: "t1"})
	})
	cancel()
	if key := <-got; key != "client:192.0.2.5" {
		t.Fatalf("principal key in the detached call = %q, want client:192.0.2.5", key)
	}
}
