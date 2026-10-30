package api

import (
	"context"
	"os"
	"testing"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/invalidation"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
	upstreamcredpg "github.com/kurra-dev/kurra/internal/upstreamcred/postgres"
)

var _ ResolvedCredentials = (*upstreamcredpg.Store)(nil)

// epochAtDrop records the resolver epoch each time credentials are dropped.
type epochAtDrop struct {
	res    *registries.Resolver
	epochs []uint64
	all    int
}

func (e *epochAtDrop) InvalidateResolved(string) { e.epochs = append(e.epochs, e.res.Epoch()) }
func (e *epochAtDrop) InvalidateAllResolved()    { e.all++ }

func TestRegistryUpstreamCaches_DropsCredentialsBeforeResolution(t *testing.T) {
	res := registries.NewResolver(nil)
	creds := &epochAtDrop{res: res}
	caches := RegistryUpstreamCaches{Resolver: res, Credentials: creds}

	before := res.Epoch()
	caches.InvalidateRegistryUpstream("t1", "r1")
	if len(creds.epochs) != 1 || creds.epochs[0] != before || res.Epoch() == before {
		t.Fatalf("credentials dropped at resolver epoch %v (before %d, after %d); want before the resolver's bump", creds.epochs, before, res.Epoch())
	}
	caches.InvalidateRegistryUpstreams()
	if creds.all != 1 {
		t.Fatalf("InvalidateRegistryUpstreams dropped all credentials %d times, want 1", creds.all)
	}
	// Without a credential cache it still drops the rest.
	RegistryUpstreamCaches{Resolver: res}.InvalidateRegistryUpstream("t1", "r1")
}

// credInstance is one instance's credential store, with its own cache, and
// its hub on the shared bus.
type credInstance struct {
	creds *upstreamcredpg.Store
	hub   *invalidation.Hub
}

func joinCredInstance(t *testing.T, bus *memBus, creds *upstreamcredpg.Store) credInstance {
	t.Helper()
	end := bus.join()
	hub := invalidation.NewHub(end, nil)
	hub.SetRegistries(RegistryUpstreamCaches{Credentials: creds})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go hub.Run(ctx)
	<-end.ready
	return credInstance{creds: creds, hub: hub}
}

func resolvedSecret(t *testing.T, s *upstreamcredpg.Store, tenantID, id string) string {
	t.Helper()
	r, err := s.Resolve(context.Background(), tenantID, id)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	return r.Secret
}

// A rotation made on one instance reaches another instance's cached
// credential through the bus at once, not after the TTL; without a bus the
// fallback drops this instance's own.
func TestUpstreamCredentialRotation_DropsResolvedOnEveryInstance(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatal(err)
	}
	o, err := orgpg.New(database).CreateOrganization(ctx, "cred-bus")
	if err != nil {
		t.Fatal(err)
	}
	tn, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, o.ID, "Team", "cred-bus-"+o.ID[:8])
	if err != nil {
		t.Fatal(err)
	}

	bus := &memBus{}
	a := joinCredInstance(t, bus, upstreamcredpg.New(database))
	b := joinCredInstance(t, bus, upstreamcredpg.New(database))
	cred, err := a.creds.Create(ctx, tn.ID, upstreamcred.New{
		Name: "bus", Scheme: upstreamcred.SchemeBearer, Secret: "old", AllowedUpstreams: []string{"https://registry.example.com"},
	})
	if err != nil {
		t.Fatal(err)
	}
	resolvedSecret(t, b.creds, tn.ID, cred.ID)

	rotate := func(s *upstreamcredpg.Store, secret string) {
		t.Helper()
		if _, err := s.Update(ctx, tn.ID, cred.ID, upstreamcred.Update{Secret: &secret}); err != nil {
			t.Fatalf("rotate: %v", err)
		}
	}
	rotate(a.creds, "new")
	if got := resolvedSecret(t, b.creds, tn.ID, cred.ID); got != "old" {
		t.Fatalf("the other instance resolved %q before the bus told it, want its cached %q", got, "old")
	}
	invalidateRegistryUpstream(Deps{UpstreamCredentials: a.creds, RegistryUpstreamInvalidator: a.hub}, tn.ID, "registry-1")
	if got := resolvedSecret(t, b.creds, tn.ID, cred.ID); got != "new" {
		t.Fatalf("the other instance resolved %q after the bus, want %q", got, "new")
	}

	// No invalidator: the instance taking the change drops its own.
	resolvedSecret(t, a.creds, tn.ID, cred.ID)
	rotate(b.creds, "newer")
	if got := resolvedSecret(t, a.creds, tn.ID, cred.ID); got != "new" {
		t.Fatalf("resolved %q, want the cached %q", got, "new")
	}
	invalidateRegistryUpstream(Deps{UpstreamCredentials: a.creds}, tn.ID, "registry-1")
	if got := resolvedSecret(t, a.creds, tn.ID, cred.ID); got != "newer" {
		t.Fatalf("after the fallback resolved %q, want %q", got, "newer")
	}
}
