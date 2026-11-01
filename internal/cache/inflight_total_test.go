package cache

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"runtime/debug"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

func TestUpstreamInflightTotalFor(t *testing.T) {
	const mib = 1 << 20
	cases := []struct {
		name     string
		memLimit int64
		part     int64
		want     int
	}{
		{"no limit", math.MaxInt64, DefaultFillPartBytes, 64},
		{"1 GiB", 1024 * mib, DefaultFillPartBytes, 792},
		{"1 GiB with 10 MiB parts", 1024 * mib, 10 * mib, 788},
		{"0.85 of a 512 MiB pod", 435 * mib, DefaultFillPartBytes, 348},
		{"256 MiB", 256 * mib, DefaultFillPartBytes, 198},
		{"64 MiB is under the floor", 64 * mib, DefaultFillPartBytes, 16},
		{"tiny", 1, DefaultFillPartBytes, 16},
		{"zero", 0, DefaultFillPartBytes, 16},
		{"4 GiB is over the ceiling", 4096 * mib, DefaultFillPartBytes, 1024},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := UpstreamInflightTotalFor(tc.memLimit, tc.part); got != tc.want {
				t.Fatalf("UpstreamInflightTotalFor(%d, %d) = %d, want %d", tc.memLimit, tc.part, got, tc.want)
			}
		})
	}
}

func TestStorageDirectFillsFor(t *testing.T) {
	const mib = 1 << 20
	cases := []struct {
		name     string
		memLimit int64
		part     int64
		want     int
	}{
		{"no limit", math.MaxInt64, DefaultFillPartBytes, 16},
		{"1 GiB", 1024 * mib, DefaultFillPartBytes, 8},
		{"1 GiB with 10 MiB parts", 1024 * mib, 10 * mib, 4},
		{"256 MiB", 256 * mib, DefaultFillPartBytes, 2},
		{"64 MiB is under the floor", 64 * mib, DefaultFillPartBytes, 2},
		{"4 GiB", 4096 * mib, DefaultFillPartBytes, 34},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := StorageDirectFillsFor(tc.memLimit, tc.part); got != tc.want {
				t.Fatalf("StorageDirectFillsFor(%d, %d) = %d, want %d", tc.memLimit, tc.part, got, tc.want)
			}
		})
	}
}

// hostHeldAdapter is heldAdapter as the upstream at host.
type hostHeldAdapter struct {
	*heldAdapter
	host string
}

func (a hostHeldAdapter) UpstreamHost() string { return a.host }

// hostSlowAdapter is slowBodyAdapter as the upstream at host; several share
// one slowBodyAdapter to count the bodies open toward all of them.
type hostSlowAdapter struct {
	*slowBodyAdapter
	host string
}

func (a hostSlowAdapter) UpstreamHost() string { return a.host }

// failingHostAdapter is an upstream at host that answers every fetch with an
// error.
type failingHostAdapter struct{ host string }

func (a failingHostAdapter) Name() string         { return "npm" }
func (a failingHostAdapter) UpstreamHost() string { return a.host }
func (a failingHostAdapter) Fetch(context.Context, registry.Artifact) (io.ReadCloser, error) {
	return nil, errors.New("upstream exploded")
}

func totalGateway(perHost, perTenant, total int, wait time.Duration) *Gateway {
	return New(storagetest.Shared{Store: memstore.New()}, WithUpstreamRateLimit(0, 0),
		WithUpstreamInflight(perHost, perTenant, wait), WithUpstreamInflightTotal(total))
}

// The replica's cap bounds artifact bodies toward different hosts from
// different tenants together: a fetch past it waits out the queue and is
// refused without reaching its upstream, while a metadata read still goes out.
func TestUpstreamInflight_TotalCapsAcrossHostsAndTenants(t *testing.T) {
	gw := totalGateway(0, 0, 3, 30*time.Millisecond)
	held := newHeldAdapter()
	var dones []<-chan error
	for i := range 3 {
		adapter := hostHeldAdapter{held, fmt.Sprintf("h%d", i)}
		dones = append(dones, fetchInBackground(gw, auth.Principal{TenantID: fmt.Sprintf("t%d", i)}, coldArt(fmt.Sprintf("a%d", i)), adapter))
	}
	waitUntil(t, "three bodies are open", func() bool { return held.fetches.Load() == 3 })

	other := hostHeldAdapter{held, "h3"}
	start := time.Now()
	_, _, err := gw.FetchWithAdapter(context.Background(), auth.Principal{TenantID: "t3"}, coldArt("a3"), other)
	requireBusy(t, err, time.Second)
	if waited := time.Since(start); waited < 30*time.Millisecond {
		t.Fatalf("refused after %s, before the queue wait ran out", waited)
	}
	if n := held.fetches.Load(); n != 3 {
		t.Fatalf("upstream fetches = %d, want 3: a refused fetch must not reach it", n)
	}
	requireNoSlots(t, gw, "tenant:t3:h3", "host:h3")

	if _, err := gw.FetchMetadataLiveStale(context.Background(), auth.Principal{TenantID: "t3"}, registry.Artifact{Ecosystem: "npm", Name: "left-pad"}, other); err != nil {
		t.Fatalf("metadata read beside a full replica cap: %v", err)
	}

	close(held.release)
	for _, done := range dones {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	requireNoSlots(t, gw, upstreamTotalKey)
}

// Never more artifact bodies open than the replica's cap under many
// concurrent cold fetches toward several hosts from several tenants, with
// the per-host and per-tenant caps off, and none held once they are done.
func TestUpstreamInflight_TotalStaysUnderTheCap(t *testing.T) {
	const totalCap = 4
	gw := totalGateway(0, 0, totalCap, 5*time.Second)
	WithUpstreamQueue(0)(gw) // every fetch queues, however many
	shared := &slowBodyAdapter{}
	var wg sync.WaitGroup
	for i := range 40 {
		adapter := hostSlowAdapter{shared, fmt.Sprintf("h%d", i%3)}
		p := auth.Principal{TenantID: fmt.Sprintf("t%d", i%5)}
		wg.Go(func() {
			art := registry.Artifact{Ecosystem: "npm", Name: fmt.Sprintf("c-%d", i), Version: "1.0.0", Path: fmt.Sprintf("c-%d.tgz", i)}
			rc, _, err := gw.FetchWithAdapter(context.Background(), p, art, adapter)
			if err != nil {
				t.Error(err)
				return
			}
			_, _ = io.Copy(io.Discard, rc)
			_ = rc.Close()
		})
	}
	wg.Wait()
	if peak := shared.bodies.Peak(); peak != totalCap {
		t.Fatalf("peak open bodies = %d, want the cap of %d", peak, totalCap)
	}
	requireNoSlots(t, gw, upstreamTotalKey)
}

// Every slot comes back however the call ends: the body is read, the upstream
// fails, the replica's cap refuses after the tenant's and host's slots were
// taken, the host's cap refuses before the replica's is reached, or the
// caller gives up while queued.
func TestUpstreamInflight_TotalNoLeakOnEveryExit(t *testing.T) {
	gw := totalGateway(1, 1, 1, 0)
	held := newHeldAdapter()
	close(held.release)
	a, b := hostHeldAdapter{held, "ha"}, hostHeldAdapter{held, "hb"}
	pa, pb := auth.Principal{TenantID: "ta"}, auth.Principal{TenantID: "tb"}
	keys := []string{upstreamTotalKey, "tenant:ta:ha", "host:ha", "tenant:tb:ha", "tenant:tb:hb", "host:hb"}
	requireFree := func(t *testing.T) {
		t.Helper()
		for _, k := range keys {
			if n := gw.inflightCaps.slots.InUse(k); n != 0 {
				t.Fatalf("%s slots held = %d, want 0", k, n)
			}
		}
	}

	for i := range 200 {
		art := coldArt(fmt.Sprintf("x%d", i))

		rc, err := gw.fetchUpstream(context.Background(), pa, art, a)
		if err != nil {
			t.Fatalf("iteration %d: %v", i, err)
		}
		_, _ = io.ReadAll(rc)
		requireFree(t)

		if _, err := gw.fetchUpstream(context.Background(), pa, art, failingHostAdapter{"ha"}); err == nil {
			t.Fatal("want the upstream's error")
		}
		requireFree(t)

		hold, err := gw.fetchUpstream(context.Background(), pa, art, a)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := gw.fetchUpstream(context.Background(), pb, art, b); !isBusy(err) {
			t.Fatalf("iteration %d: err = %v, want the replica cap's refusal", i, err)
		}
		if n := gw.inflightCaps.slots.InUse("tenant:tb:hb") + gw.inflightCaps.slots.InUse("host:hb"); n != 0 {
			t.Fatalf("iteration %d: a refused call kept %d tenant/host slots", i, n)
		}
		if _, err := gw.fetchUpstream(context.Background(), pb, art, a); !isBusy(err) {
			t.Fatalf("iteration %d: err = %v, want the host cap's refusal", i, err)
		}
		if n := gw.inflightCaps.slots.InUse(upstreamTotalKey); n != 1 {
			t.Fatalf("iteration %d: total slots held = %d, want only the holder's", i, n)
		}
		_ = hold.Close()
		requireFree(t)
	}

	t.Run("cancelled while queued", func(t *testing.T) {
		gw := totalGateway(1, 1, 1, 5*time.Second)
		for i := range 50 {
			hold, err := gw.fetchUpstream(context.Background(), pa, coldArt("held"), a)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			got := make(chan error, 1)
			go func() {
				_, err := gw.fetchUpstream(ctx, pb, coldArt("queued"), b)
				got <- err
			}()
			waitUntil(t, "the queued call holds its host's slot", func() bool { return gw.inflightCaps.slots.InUse("host:hb") == 1 })
			cancel()
			if err := <-got; !errors.Is(err, context.Canceled) || isBusy(err) {
				t.Fatalf("iteration %d: err = %v, want the caller's cancellation", i, err)
			}
			_ = hold.Close()
			requireNoSlots(t, gw, keys...)
		}
	})
}

func isBusy(err error) bool {
	var busy *ErrUpstreamBusy
	return errors.As(err, &busy)
}

// Without the option the replica's cap is derived from the Go memory limit
// the gateway is built under; WithUpstreamInflightTotal(0) turns it off.
func TestUpstreamInflight_TotalDefaultsFromTheMemoryLimit(t *testing.T) {
	prev := debug.SetMemoryLimit(1 << 30)
	gw := New(storagetest.Shared{Store: memstore.New()})
	debug.SetMemoryLimit(prev)
	if gw.inflightCaps.total != 792 {
		t.Fatalf("total under a 1 GiB limit = %d, want 792", gw.inflightCaps.total)
	}
	if n := gw.directSlots.max; n != 8 {
		t.Fatalf("storage-direct fills under a 1 GiB limit = %d, want 8", n)
	}

	gw = totalGateway(0, 0, 0, 0)
	held := newHeldAdapter()
	close(held.release)
	var bodies []io.ReadCloser
	for i := range 100 {
		rc, err := gw.fetchUpstream(context.Background(), auth.Principal{TenantID: "t"}, coldArt(fmt.Sprintf("x%d", i)), held)
		if err != nil {
			t.Fatalf("fetch %d with every cap off: %v", i, err)
		}
		bodies = append(bodies, rc)
	}
	for _, rc := range bodies {
		_ = rc.Close()
	}
}
