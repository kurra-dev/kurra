package app

import (
	"context"
	"errors"
	"os"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

type countingStore struct {
	n     atomic.Int32
	count atomic.Int32
	err   error
}

func (s *countingStore) CountTenants(context.Context) (int, error) {
	s.n.Add(1)
	return int(s.count.Load()), s.err
}

type recordingGateway struct{ last atomic.Int32 }

func (g *recordingGateway) SetUpstreamTenantCount(n int) { g.last.Store(int32(n)) }

type replicaGateway struct{ sets, last atomic.Int32 }

func (g *replicaGateway) SetUpstreamReplicas(n int) {
	g.sets.Add(1)
	g.last.Store(int32(n))
}

// The gateway is told the replica count at once and on each change, not on
// every read, and the follower stops with its context.
func TestFollowReplicas(t *testing.T) {
	var count atomic.Int32
	count.Store(3)
	gw := &replicaGateway{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		followReplicas(ctx, func() int { return int(count.Load()) }, gw, time.Millisecond)
	}()
	waitFor(t, "the first count", func() bool { return gw.last.Load() == 3 })
	time.Sleep(20 * time.Millisecond)
	if n := gw.sets.Load(); n != 1 {
		t.Fatalf("told %d times of an unchanged count", n)
	}
	count.Store(5)
	waitFor(t, "the changed count", func() bool { return gw.last.Load() == 5 })
	cancel()
	<-done
}

// The counter tells the gateway the count at once, on every period and on
// every change asked for, and stops with its context.
func TestTenantCounter(t *testing.T) {
	store, gw := &countingStore{}, &recordingGateway{}
	store.count.Store(1)
	c := newTenantCounter()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.run(ctx, store, gw, time.Hour)
	}()
	waitFor(t, "the first count", func() bool { return gw.last.Load() == 1 })
	store.count.Store(2)
	c.changed()
	c.changed() // a second ask while one is pending is the same ask
	waitFor(t, "the pushed count", func() bool { return gw.last.Load() == 2 })
	cancel()
	<-done

	store, gw = &countingStore{err: errors.New("down")}, &recordingGateway{}
	gw.last.Store(-1)
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	go newTenantCounter().run(ctx, store, gw, time.Millisecond)
	waitFor(t, "a few polls", func() bool { return store.n.Load() > 3 })
	if gw.last.Load() != -1 {
		t.Fatal("a failed count was pushed")
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// Creating or restoring a tenant through the hooked store asks for a count;
// a refused one does not.
func TestTenantCountHook(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	organization, err := orgpg.New(database).CreateOrganization(ctx, "Count")
	if err != nil {
		t.Fatal(err)
	}
	counter := newTenantCounter()
	var store tenancy.Store = tenantCountHook{Store: tenancypg.New(database, rbacpg.New(database)), counter: counter}
	asked := func() bool {
		select {
		case <-counter.kick:
			return true
		default:
			return false
		}
	}
	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := store.CreateTenantWithinLimit(ctx, organization.ID, "Count", "count-"+suffix, tenancy.TenantLimits{})
	if err != nil {
		t.Fatal(err)
	}
	if !asked() {
		t.Fatal("creating a tenant asked for no count")
	}
	if _, err := store.CreateTenantWithinLimit(ctx, organization.ID, "Count", "count-"+suffix, tenancy.TenantLimits{}); err == nil {
		t.Fatal("a second tenant took the same slug")
	}
	if asked() {
		t.Fatal("a refused create asked for a count")
	}
	if err := store.DeleteTenant(ctx, tenant.ID); err != nil {
		t.Fatal(err)
	}
	orgTenants, ok := store.(tenancy.OrgTenantStore)
	if !ok {
		t.Fatal("the hooked store is no longer an OrgTenantStore")
	}
	if _, err := orgTenants.RestoreTenantWithinLimit(ctx, organization.ID, tenant.ID, tenancy.TenantLimits{}); err != nil {
		t.Fatal(err)
	}
	if !asked() {
		t.Fatal("restoring a tenant asked for no count")
	}
}

// The host limits reach the gateway as configured, and a retired setting
// still set is warned about without stopping anything.
func TestUpstreamHostLimits(t *testing.T) {
	if upstreamHostLimits(config.Config{}) != nil {
		t.Fatal("no limits configured gave some")
	}
	got := upstreamHostLimits(config.Config{UpstreamHostLimits: map[string]config.UpstreamHostLimit{"ghcr.io": {MaxInflight: 8, RPS: 10, Burst: 20}}})
	if want := (cache.UpstreamHostLimit{MaxInflight: 8, RPS: 10, Burst: 20}); got["ghcr.io"] != want {
		t.Fatalf("ghcr.io = %+v, want %+v", got["ghcr.io"], want)
	}
	warnRemovedSettings(config.Config{RemovedSettings: []string{"KURRA_UPSTREAM_QUEUE_PER_SLOT"}})
}
