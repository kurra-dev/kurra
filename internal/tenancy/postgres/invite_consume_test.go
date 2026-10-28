package postgres_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// newInviteFixture makes a tenant and one pending invite in it.
func newInviteFixture(t *testing.T) (*tenancypg.Store, string, tenancy.Invite) {
	t.Helper()
	orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()
	organization, err := orgStore.CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Platform", uniqueSlug("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	invite, err := tenancyStore.CreateInvite(ctx, tenant.ID, uniqueSlug("octocat"), tenancy.RoleAdmin, "")
	if err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}
	return tenancyStore, tenant.ID, invite
}

// A revoked invite can't be consumed, and a consumed one can't be revoked:
// whichever lands first wins and the other reports not-found.
func TestInvite_ConsumeAndRevokeExcludeEachOther(t *testing.T) {
	ctx := context.Background()

	store, tenantID, invite := newInviteFixture(t)
	if err := store.RevokeInvite(ctx, tenantID, invite.ID); err != nil {
		t.Fatalf("RevokeInvite: %v", err)
	}
	if err := store.ConsumeInvite(ctx, invite.ID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("ConsumeInvite (revoked): got %v, want tenancy.ErrNotFound", err)
	}

	store, tenantID, invite = newInviteFixture(t)
	if err := store.ConsumeInvite(ctx, invite.ID); err != nil {
		t.Fatalf("ConsumeInvite: %v", err)
	}
	if err := store.RevokeInvite(ctx, tenantID, invite.ID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("RevokeInvite (consumed): got %v, want tenancy.ErrNotFound", err)
	}
	if err := store.ConsumeInvite(ctx, invite.ID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("ConsumeInvite (twice): got %v, want tenancy.ErrNotFound", err)
	}
}

func TestInvite_ConsumeRefusesExpired(t *testing.T) {
	ctx := context.Background()
	_, _, db := connectAndMigrateDB(t)
	store, _, invite := newInviteFixture(t)
	if _, err := db.NewUpdate().Table("pending_invites").
		Set("expires_at = now() - interval '1 minute'").
		Where("id = ?", invite.ID).
		Exec(ctx); err != nil {
		t.Fatalf("backdate expires_at: %v", err)
	}
	if err := store.ConsumeInvite(ctx, invite.ID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("ConsumeInvite (expired): got %v, want tenancy.ErrNotFound", err)
	}
}

// RestoreInvite hands a consumed invite back, and only a consumed one.
func TestInvite_Restore(t *testing.T) {
	ctx := context.Background()
	store, tenantID, invite := newInviteFixture(t)

	if err := store.RestoreInvite(ctx, invite.ID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("RestoreInvite (pending): got %v, want tenancy.ErrNotFound", err)
	}
	if err := store.ConsumeInvite(ctx, invite.ID); err != nil {
		t.Fatalf("ConsumeInvite: %v", err)
	}
	if err := store.RestoreInvite(ctx, invite.ID); err != nil {
		t.Fatalf("RestoreInvite: %v", err)
	}
	if page, err := store.ListInvites(ctx, tenantID); err != nil || len(page) != 1 || page[0].ID != invite.ID {
		t.Fatalf("ListInvites (restored): got (%+v, %v), want [invite]", page, err)
	}
	if err := store.ConsumeInvite(ctx, invite.ID); err != nil {
		t.Fatalf("ConsumeInvite (after restore): %v", err)
	}
}

// Many consumers race for one invite: exactly one wins.
func TestInvite_ParallelConsumeHasOneWinner(t *testing.T) {
	ctx := context.Background()
	store, _, invite := newInviteFixture(t)

	const n = 16
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			switch err := store.ConsumeInvite(ctx, invite.ID); {
			case err == nil:
				wins.Add(1)
			case !errors.Is(err, tenancy.ErrNotFound):
				t.Errorf("ConsumeInvite: %v", err)
			}
		}()
	}
	wg.Wait()
	if got := wins.Load(); got != 1 {
		t.Fatalf("winners = %d, want 1", got)
	}
}

// A consume racing a revoke has exactly one winner, so an accept that
// consumes first can never be undone by the revoke that follows it.
func TestInvite_ConsumeRacingRevokeHasOneWinner(t *testing.T) {
	ctx := context.Background()
	for range 20 {
		store, tenantID, invite := newInviteFixture(t)

		var consumeErr, revokeErr error
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); consumeErr = store.ConsumeInvite(ctx, invite.ID) }()
		go func() { defer wg.Done(); revokeErr = store.RevokeInvite(ctx, tenantID, invite.ID) }()
		wg.Wait()

		if (consumeErr == nil) == (revokeErr == nil) {
			t.Fatalf("consume = %v, revoke = %v, want exactly one to succeed", consumeErr, revokeErr)
		}
	}
}
