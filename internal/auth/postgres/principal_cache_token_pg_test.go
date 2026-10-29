package postgres_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/auth"
	authpg "github.com/kurra-dev/kurra/internal/auth/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/invalidation"
	"github.com/kurra-dev/kurra/internal/loadtest"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// cachedWithoutQueries checks that plaintext verifies from memory.
func (e cacheEnv) cachedWithoutQueries(t *testing.T, plaintext, what string) {
	t.Helper()
	e.tokens.WaitLastUsed()
	e.queries.Reset()
	if _, err := e.tokens.VerifyToken(e.ctx, plaintext); err != nil {
		t.Fatalf("%s: VerifyToken: %v", what, err)
	}
	if n := e.queries.Load(); n != 0 {
		t.Fatalf("%s: ran %d statements, want it still cached", what, n)
	}
}

// Revoking one token refuses it on the next request and leaves every other
// token cached, through either revocation path.
func TestVerifyTokenCache_RevokingOneTokenKeepsTheRest(t *testing.T) {
	revokes := []struct {
		name  string
		mint  func(e cacheEnv, t *testing.T) auth.Token
		revok func(e cacheEnv, tok auth.Token) error
	}{
		{"member token", func(e cacheEnv, t *testing.T) auth.Token {
			return e.mint(t, tenancy.RolePublisher, e.member(t, tenancy.RolePublisher))
		}, func(e cacheEnv, tok auth.Token) error {
			return e.tokens.RevokeToken(e.ctx, e.tenantID, tok.ID)
		}},
		{"service principal token", func(e cacheEnv, t *testing.T) auth.Token {
			sp, err := e.tokens.CreateServicePrincipal(e.ctx, e.tenantID, "ci", "", e.systemRoleID(t, tenancy.RolePublisher), "")
			if err != nil {
				t.Fatal(err)
			}
			tok, err := e.tokens.CreateServicePrincipalToken(e.ctx, e.tenantID, sp.ID, "t", nil, pullAll)
			if err != nil {
				t.Fatal(err)
			}
			return tok
		}, func(e cacheEnv, tok auth.Token) error {
			return e.tokens.RevokeServicePrincipalToken(e.ctx, e.tenantID, tok.ServicePrincipalID, tok.ID)
		}},
	}
	for _, r := range revokes {
		t.Run(r.name, func(t *testing.T) {
			e := newCacheEnv(t)
			a := r.mint(e, t)
			b := e.mint(t, tenancy.RolePublisher, e.member(t, tenancy.RolePublisher))
			e.warm(t, a.Plaintext)
			e.warm(t, b.Plaintext)
			epoch := e.tokens.PrincipalEpoch()
			if err := r.revok(e, a); err != nil {
				t.Fatal(err)
			}
			if got := e.tokens.PrincipalEpoch(); got != epoch {
				t.Fatalf("revoking one token invalidated every one (epoch %d -> %d)", epoch, got)
			}
			e.cachedWithoutQueries(t, b.Plaintext, "the other token")
			e.refused(t, a.Plaintext, "revoked")
			if err := r.revok(e, auth.Token{ID: "00000000-0000-0000-0000-000000000000", ServicePrincipalID: a.ServicePrincipalID}); !errors.Is(err, tenancy.ErrNotFound) {
				t.Fatalf("revoking an unknown token: %v, want ErrNotFound", err)
			}
		})
	}
}

// A write to api_tokens that is not marked as one token's still empties
// the whole cache.
func TestVerifyTokenCache_UnmarkedTokenWriteFlushesEverything(t *testing.T) {
	e := newCacheEnv(t)
	owner := e.member(t, tenancy.RolePublisher)
	a, b := e.mint(t, tenancy.RolePublisher, owner), e.mint(t, tenancy.RolePublisher, owner)
	e.warm(t, a.Plaintext)
	e.warm(t, b.Plaintext)
	epoch := e.tokens.PrincipalEpoch()
	if _, err := e.database.NewRaw("UPDATE api_tokens SET name = 'renamed' WHERE id = ?", a.ID).Exec(e.ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.tokens.PrincipalEpoch(); got == epoch {
		t.Fatal("an unmarked write to api_tokens left the cache")
	}
	e.queries.Reset()
	if _, err := e.tokens.VerifyToken(e.ctx, b.Plaintext); err != nil || e.queries.Load() == 0 {
		t.Fatalf("the other token: %v, %d statements, want it read again", err, e.queries.Load())
	}
}

// A one-token write made inside a transaction invalidates that token once
// the transaction has committed, so a verification that read the old row
// while it was open is not served after.
func TestVerifyTokenCache_OneTokenWriteInsideATransaction(t *testing.T) {
	e := newCacheEnv(t)
	owner := e.member(t, tenancy.RolePublisher)
	a, b := e.mint(t, tenancy.RolePublisher, owner), e.mint(t, tenancy.RolePublisher, owner)
	e.warm(t, b.Plaintext)
	epoch := e.tokens.PrincipalEpoch()
	err := e.tokens.ChangeOneToken(e.ctx, func(ctx context.Context) ([][]byte, error) {
		var hashes [][]byte
		err := e.database.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
			var rows []struct {
				TokenHash []byte `bun:"token_hash"`
			}
			if err := tx.NewRaw("UPDATE api_tokens SET revoked_at = now() WHERE id = ? RETURNING token_hash", a.ID).Scan(ctx, &rows); err != nil {
				return err
			}
			// Not committed yet: this fills the cache with the live row.
			if _, err := e.tokens.VerifyToken(e.ctx, a.Plaintext); err != nil {
				t.Errorf("VerifyToken while the revoke is uncommitted: %v", err)
			}
			for _, r := range rows {
				hashes = append(hashes, r.TokenHash)
			}
			return nil
		})
		return hashes, err
	})
	if err != nil {
		t.Fatal(err)
	}
	e.refused(t, a.Plaintext, "revoked in a committed transaction")
	if got := e.tokens.PrincipalEpoch(); got != epoch {
		t.Fatalf("the one-token write invalidated every token (epoch %d -> %d)", epoch, got)
	}
	e.cachedWithoutQueries(t, b.Plaintext, "the other token")
}

// A write marked as one token's that changes more than one token, or any
// other table a verification reads, empties the whole cache.
func TestVerifyTokenCache_OneTokenWriteThatIsNot(t *testing.T) {
	writes := []struct {
		name  string
		write func(e cacheEnv, a auth.Token) func(ctx context.Context) ([][]byte, error)
	}{
		{"two tokens", func(e cacheEnv, a auth.Token) func(ctx context.Context) ([][]byte, error) {
			return func(ctx context.Context) ([][]byte, error) {
				_, err := e.database.NewRaw("UPDATE api_tokens SET name = 'x' WHERE tenant_id = ?", e.tenantID).Exec(ctx)
				return [][]byte{auth.HashToken(a.Plaintext)}, err
			}
		}},
		{"a membership too", func(e cacheEnv, a auth.Token) func(ctx context.Context) ([][]byte, error) {
			return func(ctx context.Context) ([][]byte, error) {
				if _, err := e.database.NewRaw("UPDATE api_tokens SET name = 'x' WHERE id = ?", a.ID).Exec(ctx); err != nil {
					return nil, err
				}
				_, err := e.database.NewRaw("UPDATE memberships SET role_id = role_id WHERE tenant_id = ?", e.tenantID).Exec(ctx)
				return [][]byte{auth.HashToken(a.Plaintext)}, err
			}
		}},
		{"no hash returned", func(e cacheEnv, a auth.Token) func(ctx context.Context) ([][]byte, error) {
			return func(ctx context.Context) ([][]byte, error) {
				_, err := e.database.NewRaw("UPDATE api_tokens SET name = 'x' WHERE id = ?", a.ID).Exec(ctx)
				return nil, err
			}
		}},
	}
	for _, w := range writes {
		t.Run(w.name, func(t *testing.T) {
			e := newCacheEnv(t)
			owner := e.member(t, tenancy.RolePublisher)
			a, b := e.mint(t, tenancy.RolePublisher, owner), e.mint(t, tenancy.RolePublisher, owner)
			e.warm(t, b.Plaintext)
			epoch := e.tokens.PrincipalEpoch()
			if err := e.tokens.ChangeOneToken(e.ctx, w.write(e, a)); err != nil {
				t.Fatal(err)
			}
			if got := e.tokens.PrincipalEpoch(); got == epoch {
				t.Fatal("the cache was kept")
			}
		})
	}
}

// Revoking one token on one instance refuses it on another through the
// invalidation bus, and leaves that instance's other cached tokens cached.
func TestVerifyTokenCache_OtherInstancesDropOnlyTheRevokedToken(t *testing.T) {
	e := newCacheEnv(t)
	otherDB, err := db.Connect(e.ctx, os.Getenv("KURRA_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = otherDB.Close() })
	otherQueries := new(loadtest.Counter)
	otherDB.AddQueryHook(queryCounter{otherQueries})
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
		s.NotifyTokenPrincipalChanges(hub.InvalidateTokenPrincipal)
		go hub.Run(ctx)
		<-ep.ready
	}

	owner := e.member(t, tenancy.RolePublisher)
	a, b := e.mint(t, tenancy.RolePublisher, owner), e.mint(t, tenancy.RolePublisher, owner)
	for _, tok := range []auth.Token{a, b} {
		if _, err := other.VerifyToken(e.ctx, tok.Plaintext); err != nil {
			t.Fatal(err)
		}
	}
	other.WaitLastUsed()
	epoch := other.PrincipalEpoch()
	if err := e.tokens.RevokeToken(e.ctx, e.tenantID, a.ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		_, err := other.VerifyToken(e.ctx, a.Plaintext)
		if errors.Is(err, auth.ErrInvalidToken) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the other instance still accepts the revoked token: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := other.PrincipalEpoch(); got != epoch {
		t.Fatalf("the other instance dropped every token (epoch %d -> %d)", epoch, got)
	}
	otherQueries.Reset()
	if _, err := other.VerifyToken(e.ctx, b.Plaintext); err != nil || otherQueries.Load() != 0 {
		t.Fatalf("the other token on the other instance: %v, %d statements, want it still cached", err, otherQueries.Load())
	}
}
