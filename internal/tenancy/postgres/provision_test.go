package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/orgaccess"
	orgaccesspg "github.com/kurra-dev/kurra/internal/orgaccess/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func TestProvisionOrganization_CreatorIsAdminAndOwner(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()
	got, err := e.tenancy.ProvisionOrganization(ctx, tenancy.NewOrganization{
		Name: "Acme", TenantName: "Platform", TenantSlug: uniqueSlug("t"), OwnerEmail: "founder@example.com",
	})
	if err != nil {
		t.Fatalf("ProvisionOrganization: %v", err)
	}
	if got.Tenant.OrganizationID != got.Organization.ID || got.Owner.OrganizationID != got.Organization.ID {
		t.Fatalf("rows not linked: %+v", got)
	}
	ms, err := e.tenancy.GetMembership(ctx, got.Owner.ID, got.Tenant.ID)
	if err != nil || ms.Role != tenancy.RoleAdmin {
		t.Fatalf("tenant membership: %+v err=%v, want admin", ms, err)
	}
	om, err := orgaccesspg.New(e.db).GetMembership(ctx, got.Owner.ID, got.Organization.ID)
	if err != nil || om.Role != tenancy.OrgRoleOwner {
		t.Fatalf("org membership: %+v err=%v, want owner", om, err)
	}
}

func TestProvisionOrganization_WithoutOwner(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()
	got, err := e.tenancy.ProvisionOrganization(ctx, tenancy.NewOrganization{
		Name: "Default", TenantName: "Default", TenantSlug: uniqueSlug("t"),
	})
	if err != nil {
		t.Fatalf("ProvisionOrganization: %v", err)
	}
	if got.Owner.ID != "" {
		t.Fatalf("owner created without an email: %+v", got.Owner)
	}
	list, err := orgaccesspg.New(e.db).ListMemberships(ctx, got.Organization.ID)
	if err != nil || len(list) != 0 {
		t.Fatalf("memberships: %+v err=%v, want none", list, err)
	}
}

// A failure after the organization row is inserted rolls the whole
// provisioning back: no organization is left without its owner.
func TestProvisionOrganization_IsAtomic(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()
	_, taken := e.orgAndTenant(t)
	tn, err := e.tenancy.GetTenant(ctx, taken)
	if err != nil {
		t.Fatal(err)
	}
	name := uniqueSlug("atomic-org")
	if _, err := e.tenancy.ProvisionOrganization(ctx, tenancy.NewOrganization{
		Name: name, TenantName: "Platform", TenantSlug: tn.Slug, OwnerEmail: "founder@example.com",
	}); err == nil {
		t.Fatal("ProvisionOrganization with a taken tenant slug succeeded")
	}
	var n int
	if err := e.db.NewRaw("SELECT count(*) FROM organizations WHERE name = ?", name).Scan(ctx, &n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("%d organizations left behind by a failed provisioning", n)
	}
}

// Removing an organization's owner from their last tenant keeps their user
// row, and with it the owner membership.
func TestRemoveMember_KeepsAnOwnersUser(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()
	got, err := e.tenancy.ProvisionOrganization(ctx, tenancy.NewOrganization{
		Name: "Acme", TenantName: "Platform", TenantSlug: uniqueSlug("t"), OwnerEmail: "founder@example.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	e.add(t, got.Organization.ID, got.Tenant.ID, "second-admin@example.com", tenancy.RoleAdmin)

	res, err := e.tenancy.RemoveMember(ctx, got.Tenant.ID, got.Owner.ID)
	if err != nil {
		t.Fatalf("RemoveMember: %v", err)
	}
	if res.UserDeleted {
		t.Fatal("the owner's user row was deleted")
	}
	if _, err := orgaccesspg.New(e.db).GetMembership(ctx, got.Owner.ID, got.Organization.ID); err != nil {
		t.Fatalf("owner membership after leaving the tenant: %v", err)
	}

	// A user with no organization role still goes with their last tenant.
	plain := e.add(t, got.Organization.ID, got.Tenant.ID, "member@example.com", tenancy.RoleReader)
	res, err = e.tenancy.RemoveMember(ctx, got.Tenant.ID, plain.ID)
	if err != nil || !res.UserDeleted {
		t.Fatalf("RemoveMember of a plain member: %+v err=%v, want the user deleted", res, err)
	}
}

func TestDeleteUser_KeepsAnOwnersUser(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()
	got, err := e.tenancy.ProvisionOrganization(ctx, tenancy.NewOrganization{
		Name: "Acme", TenantName: "Platform", TenantSlug: uniqueSlug("t"), OwnerEmail: "founder@example.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.tenancy.DeleteUser(ctx, got.Owner.ID); err != nil {
		t.Fatalf("DeleteUser: %v", err)
	}
	if _, err := e.tenancy.GetUser(ctx, got.Owner.ID); err != nil {
		t.Fatalf("owner's user row: %v", err)
	}
	if _, err := orgaccesspg.New(e.db).GetMembership(ctx, got.Owner.ID, got.Organization.ID); errors.Is(err, orgaccess.ErrNotFound) {
		t.Fatal("owner membership removed with the user")
	}
}

// Racing first sign-ins leave exactly one owner, who also administers the
// tenant.
func TestClaimOrganizationOwner_OneWinner(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()
	orgID, tenantID := e.orgAndTenant(t)

	var wg sync.WaitGroup
	var mu sync.Mutex
	var winners []tenancy.User
	for i := range 8 {
		wg.Go(func() {
			u, claimed, err := e.tenancy.ClaimOrganizationOwner(ctx, tenantID, fmt.Sprintf("person%d@example.com", i))
			if err != nil {
				t.Errorf("ClaimOrganizationOwner: %v", err)
				return
			}
			if claimed {
				mu.Lock()
				winners = append(winners, u)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if len(winners) != 1 {
		t.Fatalf("%d claims succeeded, want 1", len(winners))
	}
	owner := winners[0]
	om, err := orgaccesspg.New(e.db).GetMembership(ctx, owner.ID, orgID)
	if err != nil || om.Role != tenancy.OrgRoleOwner {
		t.Fatalf("org membership: %+v err=%v, want owner", om, err)
	}
	ms, err := e.tenancy.GetMembership(ctx, owner.ID, tenantID)
	if err != nil || ms.Role != tenancy.RoleAdmin {
		t.Fatalf("tenant membership: %+v err=%v, want admin", ms, err)
	}

	// The same person retrying (their sign-in failed after the claim) gets
	// the same user back; anyone else is refused.
	again, claimed, err := e.tenancy.ClaimOrganizationOwner(ctx, tenantID, strings.ToUpper(owner.Email))
	if err != nil || !claimed || again.ID != owner.ID {
		t.Fatalf("retry by the owner: %+v claimed=%v err=%v, want %s", again, claimed, err, owner.ID)
	}
	if _, claimed, err := e.tenancy.ClaimOrganizationOwner(ctx, tenantID, "late@example.com"); err != nil || claimed {
		t.Fatalf("late claim: claimed=%v err=%v, want refused", claimed, err)
	}
}

// An existing user is promoted rather than duplicated.
func TestClaimOrganizationOwner_PromotesAnExistingUser(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()
	orgID, tenantID := e.orgAndTenant(t)
	existing := e.add(t, orgID, tenantID, "reader@example.com", tenancy.RoleReader)

	u, claimed, err := e.tenancy.ClaimOrganizationOwner(ctx, tenantID, "reader@example.com")
	if err != nil || !claimed || u.ID != existing.ID {
		t.Fatalf("claim: %+v claimed=%v err=%v, want user %s", u, claimed, err, existing.ID)
	}
	ms, err := e.tenancy.GetMembership(ctx, u.ID, tenantID)
	if err != nil || ms.Role != tenancy.RoleAdmin {
		t.Fatalf("tenant membership: %+v err=%v, want admin", ms, err)
	}
}
