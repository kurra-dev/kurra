package postgres_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uptrace/bun"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/kurra-dev/kurra/internal/auth"
	authpg "github.com/kurra-dev/kurra/internal/auth/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/invalidation"
	"github.com/kurra-dev/kurra/internal/loadtest"
	"github.com/kurra-dev/kurra/internal/rbac"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// cacheEnv is a scopeEnv whose database counts its statements.
type cacheEnv struct {
	scopeEnv
	queries *loadtest.Counter
}

func newCacheEnv(t *testing.T) cacheEnv {
	t.Helper()
	e := cacheEnv{scopeEnv: newScopeEnv(t), queries: new(loadtest.Counter)}
	e.database.AddQueryHook(queryCounter{e.queries})
	t.Cleanup(e.tokens.WaitLastUsed)
	return e
}

// warm verifies plaintext and checks that the next verification is served
// from memory, so what follows tests a cached token.
func (e cacheEnv) warm(t *testing.T, plaintext string) auth.Principal {
	t.Helper()
	if _, err := e.tokens.VerifyToken(e.ctx, plaintext); err != nil {
		t.Fatalf("VerifyToken: %v", err)
	}
	e.tokens.WaitLastUsed()
	e.queries.Reset()
	p, err := e.tokens.VerifyToken(e.ctx, plaintext)
	if err != nil {
		t.Fatalf("VerifyToken (cached): %v", err)
	}
	if n := e.queries.Load(); n != 0 {
		t.Fatalf("a repeat verification ran %d statements, want it served from memory", n)
	}
	return p
}

func (e cacheEnv) refused(t *testing.T, plaintext, what string) {
	t.Helper()
	if _, err := e.tokens.VerifyToken(e.ctx, plaintext); !errors.Is(err, auth.ErrInvalidToken) {
		t.Fatalf("%s: VerifyToken err = %v, want ErrInvalidToken on the very next request", what, err)
	}
}

func (e cacheEnv) mint(t *testing.T, role tenancy.Role, owner string) auth.Token {
	t.Helper()
	tok, err := e.tokens.CreateToken(e.ctx, e.tenantID, "ci", role, owner)
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}
	return tok
}

// Every change that ends a token's authority reaches a cached token on the
// next request through this instance.
func TestVerifyTokenCache_FencesHoldOnTheNextRequest(t *testing.T) {
	t.Run("token revoked", func(t *testing.T) {
		e := newCacheEnv(t)
		tok := e.mint(t, tenancy.RolePublisher, e.member(t, tenancy.RolePublisher))
		e.warm(t, tok.Plaintext)
		if err := e.tokens.RevokeToken(e.ctx, e.tenantID, tok.ID); err != nil {
			t.Fatal(err)
		}
		e.refused(t, tok.Plaintext, "revoked")
	})

	t.Run("tenant soft-deleted", func(t *testing.T) {
		e := newCacheEnv(t)
		tok := e.mint(t, tenancy.RoleAdmin, e.member(t, tenancy.RoleAdmin))
		e.warm(t, tok.Plaintext)
		if err := e.tenancy.DeleteTenant(e.ctx, e.tenantID); err != nil {
			t.Fatal(err)
		}
		e.refused(t, tok.Plaintext, "tenant deleted")
	})

	t.Run("owner's membership removed", func(t *testing.T) {
		e := newCacheEnv(t)
		owner := e.member(t, tenancy.RolePublisher)
		tok := e.mint(t, tenancy.RolePublisher, owner)
		e.warm(t, tok.Plaintext)
		if err := e.tenancy.RemoveMembership(e.ctx, owner, e.tenantID); err != nil {
			t.Fatal(err)
		}
		e.refused(t, tok.Plaintext, "membership removed")
	})

	t.Run("owner removed from the tenant in a transaction", func(t *testing.T) {
		e := newCacheEnv(t)
		e.member(t, tenancy.RoleAdmin) // not the last admin
		owner := e.member(t, tenancy.RolePublisher)
		tok := e.mint(t, tenancy.RolePublisher, owner)
		e.warm(t, tok.Plaintext)
		if _, err := e.tenancy.RemoveMember(e.ctx, e.tenantID, owner); err != nil {
			t.Fatal(err)
		}
		e.refused(t, tok.Plaintext, "member removed")
	})

	t.Run("owner downgraded", func(t *testing.T) {
		e := newCacheEnv(t)
		owner := e.member(t, tenancy.RolePublisher)
		tok := e.mint(t, tenancy.RolePublisher, owner)
		e.warm(t, tok.Plaintext)
		if _, err := e.tenancy.ChangeMemberRole(e.ctx, e.tenantID, owner, tenancy.RoleReader); err != nil {
			t.Fatal(err)
		}
		e.refused(t, tok.Plaintext, "owner downgraded")
	})

	t.Run("owner's role is the ceiling at once", func(t *testing.T) {
		e := newCacheEnv(t)
		owner := e.member(t, tenancy.RoleAdmin)
		e.member(t, tenancy.RoleAdmin) // not the last admin
		tok := e.mint(t, tenancy.RoleReader, owner)
		if p := e.warm(t, tok.Plaintext); p.OwnerRoleID != e.systemRoleID(t, tenancy.RoleAdmin) {
			t.Fatalf("owner role = %s", p.OwnerRoleID)
		}
		if _, err := e.tenancy.ChangeMemberRole(e.ctx, e.tenantID, owner, tenancy.RoleReader); err != nil {
			t.Fatal(err)
		}
		p, err := e.tokens.VerifyToken(e.ctx, tok.Plaintext)
		if err != nil || p.OwnerRoleID != e.systemRoleID(t, tenancy.RoleReader) {
			t.Fatalf("after the change: owner role %s, %v, want reader's", p.OwnerRoleID, err)
		}
	})

	t.Run("owner deleted", func(t *testing.T) {
		e := newCacheEnv(t)
		owner := e.member(t, tenancy.RolePublisher)
		tok := e.mint(t, tenancy.RolePublisher, owner)
		e.warm(t, tok.Plaintext)
		if err := e.tenancy.DeleteUser(e.ctx, owner); err != nil {
			t.Fatal(err)
		}
		// The cascade unattributes the token; what verifies now is read
		// afresh, not the deleted owner's principal.
		if p, err := e.tokens.VerifyToken(e.ctx, tok.Plaintext); err == nil && p.UserID == owner {
			t.Fatalf("served the deleted owner's cached principal: %+v", p)
		}
	})

	spCases := []struct {
		name   string
		change func(e cacheEnv, spID string) error
	}{
		{"service principal disabled", func(e cacheEnv, spID string) error {
			on := true
			_, err := e.tokens.UpdateServicePrincipal(e.ctx, e.tenantID, spID, auth.ServicePrincipalUpdate{Disabled: &on})
			return err
		}},
		{"service principal deleted", func(e cacheEnv, spID string) error {
			_, err := e.tokens.DeleteServicePrincipal(e.ctx, e.tenantID, spID)
			return err
		}},
	}
	for _, c := range spCases {
		t.Run(c.name, func(t *testing.T) {
			e := newCacheEnv(t)
			sp, err := e.tokens.CreateServicePrincipal(e.ctx, e.tenantID, "ci", "", e.systemRoleID(t, tenancy.RolePublisher), "")
			if err != nil {
				t.Fatal(err)
			}
			tok, err := e.tokens.CreateServicePrincipalToken(e.ctx, e.tenantID, sp.ID, "t", nil, pullAll)
			if err != nil {
				t.Fatal(err)
			}
			e.warm(t, tok.Plaintext)
			if err := c.change(e, sp.ID); err != nil {
				t.Fatal(err)
			}
			e.refused(t, tok.Plaintext, c.name)
		})
	}

	t.Run("service principal's role narrowed", func(t *testing.T) {
		e := newCacheEnv(t)
		reader := e.systemRoleID(t, tenancy.RoleReader)
		sp, err := e.tokens.CreateServicePrincipal(e.ctx, e.tenantID, "ci", "", e.systemRoleID(t, tenancy.RolePublisher), "")
		if err != nil {
			t.Fatal(err)
		}
		tok, err := e.tokens.CreateServicePrincipalToken(e.ctx, e.tenantID, sp.ID, "t", nil, pullAll)
		if err != nil {
			t.Fatal(err)
		}
		e.warm(t, tok.Plaintext)
		if _, err := e.tokens.UpdateServicePrincipal(e.ctx, e.tenantID, sp.ID, auth.ServicePrincipalUpdate{RoleID: &reader}); err != nil {
			t.Fatal(err)
		}
		if p, err := e.tokens.VerifyToken(e.ctx, tok.Plaintext); err != nil || p.OwnerRoleID != reader {
			t.Fatalf("owner role = %s, %v, want reader's", p.OwnerRoleID, err)
		}
	})

	t.Run("bootstrap token graduated", func(t *testing.T) {
		e := newCacheEnv(t)
		tokens := auth.NewInstrumentedTokenStore(e.tokens, tracenoop.NewTracerProvider(), nil)
		boot, err := tokens.CreateToken(e.ctx, e.tenantID, auth.BootstrapTokenName, tenancy.RoleAdmin, "")
		if err != nil {
			t.Fatal(err)
		}
		if p := e.warm(t, boot.Plaintext); !p.BootstrapToken {
			t.Fatalf("principal = %+v, want the bootstrap token", p)
		}
		if _, err := tokens.CreateToken(e.ctx, e.tenantID, "admin", tenancy.RoleAdmin, e.member(t, tenancy.RoleAdmin)); err != nil {
			t.Fatal(err)
		}
		e.refused(t, boot.Plaintext, "bootstrap token after a real admin token exists")
	})

	t.Run("custom role renamed", func(t *testing.T) {
		e := newCacheEnv(t)
		rbacStore := rbacpg.New(e.database)
		role, err := rbacStore.CreateRole(e.ctx, e.tenantID, uniqueSlug("ci-role"), "", rbactest.Keys(rbac.PermissionNPMPull))
		if err != nil {
			t.Fatal(err)
		}
		tok := e.mint(t, tenancy.Role(role.Name), e.member(t, tenancy.RoleAdmin))
		e.warm(t, tok.Plaintext)
		renamed := uniqueSlug("renamed")
		if _, err := rbacStore.UpdateRole(e.ctx, role.ID, renamed, "", rbactest.Keys(rbac.PermissionNPMPull)); err != nil {
			t.Fatal(err)
		}
		if p, err := e.tokens.VerifyToken(e.ctx, tok.Plaintext); err != nil || string(p.Role) != renamed {
			t.Fatalf("role = %q, %v, want %q", p.Role, err, renamed)
		}
	})

	t.Run("tenant moved to another organization", func(t *testing.T) {
		e := newCacheEnv(t)
		tok := e.mint(t, tenancy.RoleAdmin, e.member(t, tenancy.RoleAdmin))
		e.warm(t, tok.Plaintext)
		var otherOrg string
		if err := e.database.NewRaw("INSERT INTO organizations (name) VALUES ('Other') RETURNING id").Scan(e.ctx, &otherOrg); err != nil {
			t.Fatal(err)
		}
		if _, err := e.database.NewRaw("UPDATE tenants SET organization_id = ? WHERE id = ?", otherOrg, e.tenantID).Exec(e.ctx); err != nil {
			t.Fatal(err)
		}
		if p, err := e.tokens.VerifyToken(e.ctx, tok.Plaintext); err != nil || p.OrganizationID != otherOrg {
			t.Fatalf("organization = %s, %v, want %s", p.OrganizationID, err, otherOrg)
		}
	})

	t.Run("token expires", func(t *testing.T) {
		e := newCacheEnv(t)
		expires := time.Now().Add(1500 * time.Millisecond)
		tok, err := e.tokens.CreateTokenWithExpiry(e.ctx, e.tenantID, "short", tenancy.RoleAdmin, e.member(t, tenancy.RoleAdmin), expires)
		if err != nil {
			t.Fatal(err)
		}
		e.warm(t, tok.Plaintext)
		time.Sleep(time.Until(expires) + 50*time.Millisecond)
		e.refused(t, tok.Plaintext, "past its expiry, well inside the cache's TTL")
	})
}

// A write inside a transaction invalidates when the transaction commits, so
// a verification that read the old rows while it was open is not served
// after.
func TestVerifyTokenCache_WriteInsideATransaction(t *testing.T) {
	e := newCacheEnv(t)
	tok := e.mint(t, tenancy.RolePublisher, e.member(t, tenancy.RolePublisher))
	e.warm(t, tok.Plaintext)
	err := e.database.RunInTx(e.ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if _, err := tx.NewRaw("UPDATE api_tokens SET revoked_at = now() WHERE id = ?", tok.ID).Exec(ctx); err != nil {
			return err
		}
		// Not committed yet: another connection still sees the token live,
		// and this fills the cache after the statement's invalidation.
		if _, err := e.tokens.VerifyToken(e.ctx, tok.Plaintext); err != nil {
			t.Errorf("VerifyToken while the revoke is uncommitted: %v", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	e.refused(t, tok.Plaintext, "revoked in a committed transaction")
}

// A failed verification is never remembered.
func TestVerifyTokenCache_FailuresReadTheDatabase(t *testing.T) {
	e := newCacheEnv(t)
	unknown := "kurra_" + strings.Repeat("0", 64)
	for i := range 3 {
		e.queries.Reset()
		e.refused(t, unknown, "unknown token")
		if e.queries.Load() == 0 {
			t.Fatalf("attempt %d answered from memory", i)
		}
	}
	tok := e.mint(t, tenancy.RoleAdmin, e.member(t, tenancy.RoleAdmin))
	if _, err := e.tokens.VerifyToken(e.ctx, tok.Plaintext); err != nil {
		t.Fatalf("a token minted a moment ago: %v", err)
	}
}

// Minting a token (one per CI job, say) leaves every cached token cached.
func TestVerifyTokenCache_MintingKeepsTheCache(t *testing.T) {
	e := newCacheEnv(t)
	owner := e.member(t, tenancy.RolePublisher)
	tok := e.mint(t, tenancy.RolePublisher, owner)
	e.warm(t, tok.Plaintext)
	epoch := e.tokens.PrincipalEpoch()
	reg := e.registry(t, e.tenantID)
	if _, err := e.tokens.CreateScopedToken(e.ctx, e.tenantID, "job", tenancy.RolePublisher, owner, nil,
		auth.TokenScope{Permissions: rbactest.Keys(rbac.PermissionNPMPull), RegistryScope: auth.RegistryScopeSelected, RegistryIDs: []string{reg}}); err != nil {
		t.Fatal(err)
	}
	if got := e.tokens.PrincipalEpoch(); got != epoch {
		t.Fatalf("minting a token invalidated the cache (epoch %d -> %d)", epoch, got)
	}
	e.warm(t, tok.Plaintext)
}

// last_used_at is written at most once a minute per token, without
// invalidating anything.
func TestVerifyTokenCache_LastUsedDebounced(t *testing.T) {
	e := newCacheEnv(t)
	var writes loadtest.Counter
	e.database.AddQueryHook(lastUsedCounter{&writes})
	tok := e.mint(t, tenancy.RoleAdmin, e.member(t, tenancy.RoleAdmin))
	epoch := e.tokens.PrincipalEpoch()
	for range 5 {
		if _, err := e.tokens.VerifyToken(e.ctx, tok.Plaintext); err != nil {
			t.Fatal(err)
		}
	}
	e.tokens.WaitLastUsed()
	if n := writes.Load(); n != 1 {
		t.Fatalf("last_used_at writes = %d, want 1", n)
	}
	if got := e.tokens.PrincipalEpoch(); got != epoch {
		t.Fatalf("recording a use invalidated the cache (epoch %d -> %d)", epoch, got)
	}
	page, err := e.tokens.ListTokens(e.ctx, e.tenantID, auth.TokenListFilter{})
	if err != nil || len(page.Records) != 1 || page.Records[0].LastUsedAt == nil {
		t.Fatalf("ListTokens = %+v, %v, want last_used_at set", page.Records, err)
	}
}

type lastUsedCounter struct{ n *loadtest.Counter }

func (c lastUsedCounter) BeforeQuery(ctx context.Context, _ *bun.QueryEvent) context.Context {
	return ctx
}

func (c lastUsedCounter) AfterQuery(_ context.Context, e *bun.QueryEvent) {
	if strings.Contains(e.Query, "last_used_at = now()") {
		c.n.Add(1)
	}
}

// Concurrent verifications of one token and of many stay correct, and a
// revoke reaches all of them.
func TestVerifyTokenCache_Concurrent(t *testing.T) {
	e := newCacheEnv(t)
	owner := e.member(t, tenancy.RolePublisher)
	shared := e.mint(t, tenancy.RolePublisher, owner)
	var distinct []auth.Token
	for range 16 {
		distinct = append(distinct, e.mint(t, tenancy.RolePublisher, owner))
	}

	var wg sync.WaitGroup
	for w := range 32 {
		wg.Go(func() {
			for i := range 20 {
				tok := shared
				if w%2 == 1 {
					tok = distinct[(w+i)%len(distinct)]
				}
				p, err := e.tokens.VerifyToken(e.ctx, tok.Plaintext)
				if err != nil || p.TokenID != tok.ID || p.TenantID != e.tenantID {
					t.Errorf("VerifyToken = %+v, %v", p, err)
					return
				}
			}
		})
	}
	wg.Wait()

	if err := e.tokens.RevokeToken(e.ctx, e.tenantID, shared.ID); err != nil {
		t.Fatal(err)
	}
	for range 32 {
		wg.Go(func() {
			if _, err := e.tokens.VerifyToken(e.ctx, shared.Plaintext); !errors.Is(err, auth.ErrInvalidToken) {
				t.Errorf("after revoke: %v", err)
			}
		})
	}
	wg.Wait()
}

// memBus connects two hubs in memory.
type memBus struct {
	mu    sync.Mutex
	peers []*memEndpoint
}

type memEndpoint struct {
	bus    *memBus
	handle func(invalidation.Event)
	ready  chan struct{}
}

func (b *memBus) join() *memEndpoint {
	ep := &memEndpoint{bus: b, ready: make(chan struct{})}
	b.mu.Lock()
	b.peers = append(b.peers, ep)
	b.mu.Unlock()
	return ep
}

func (ep *memEndpoint) Publish(_ context.Context, e invalidation.Event) error {
	ep.bus.mu.Lock()
	peers := append([]*memEndpoint(nil), ep.bus.peers...)
	ep.bus.mu.Unlock()
	for _, p := range peers {
		if p == ep {
			continue
		}
		p.bus.mu.Lock()
		handle := p.handle
		p.bus.mu.Unlock()
		if handle != nil {
			handle(e)
		}
	}
	return nil
}

func (ep *memEndpoint) Subscribe(ctx context.Context, ready func(), handle func(invalidation.Event)) error {
	ep.bus.mu.Lock()
	ep.handle = handle
	ep.bus.mu.Unlock()
	ready()
	close(ep.ready)
	<-ctx.Done()
	return nil
}

// A revoke on one instance reaches another instance's cached token through
// the invalidation bus, well inside the TTL.
func TestVerifyTokenCache_OtherInstancesAreTold(t *testing.T) {
	e := newCacheEnv(t)
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	otherDB, err := db.Connect(e.ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = otherDB.Close() })
	other := authpg.New(otherDB, rbacpg.New(otherDB))
	t.Cleanup(other.WaitLastUsed)

	bus := &memBus{}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	for _, s := range []*authpg.Store{e.tokens, other} {
		ep := bus.join()
		hub := invalidation.NewHub(ep, nil)
		hub.SetPrincipals(s)
		s.NotifyPrincipalChanges(hub.InvalidatePrincipals)
		go hub.Run(ctx)
		<-ep.ready
	}

	tok := e.mint(t, tenancy.RolePublisher, e.member(t, tenancy.RolePublisher))
	if _, err := other.VerifyToken(e.ctx, tok.Plaintext); err != nil {
		t.Fatal(err)
	}
	if err := e.tokens.RevokeToken(e.ctx, e.tenantID, tok.ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		_, err := other.VerifyToken(e.ctx, tok.Plaintext)
		if errors.Is(err, auth.ErrInvalidToken) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the other instance still accepts the revoked token: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
