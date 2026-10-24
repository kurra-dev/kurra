package postgres_test

import (
	"context"
	"slices"
	"testing"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

func (e *membersEnv) invite(t *testing.T, tenantID, login string, role tenancy.Role, invitedBy string) {
	t.Helper()
	if _, err := e.tenancy.CreateInvite(context.Background(), tenantID, login, role, invitedBy); err != nil {
		t.Fatalf("CreateInvite(%s): %v", login, err)
	}
}

// pendingLogins is the sorted logins of the tenant's pending invites.
func (e *membersEnv) pendingLogins(t *testing.T, tenantID string) []string {
	t.Helper()
	invs, err := e.tenancy.ListInvites(context.Background(), tenantID)
	if err != nil {
		t.Fatalf("ListInvites: %v", err)
	}
	out := make([]string, len(invs))
	for i, inv := range invs {
		out[i] = inv.GitHubLogin
	}
	slices.Sort(out)
	return out
}

// Demoting an inviter withdraws their invites that grant more than the new
// role; invites within it, other members' invites and unattributed invites
// stay.
func TestChangeMemberRole_WithdrawsInvitesBeyondTheNewRole(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()
	orgID, tenantID := e.orgAndTenant(t)
	e.add(t, orgID, tenantID, "root@example.com", tenancy.RoleAdmin)
	u := e.add(t, orgID, tenantID, "inviter@example.com", tenancy.RoleAdmin)
	other := e.add(t, orgID, tenantID, "other@example.com", tenancy.RoleAdmin)

	e.invite(t, tenantID, "accomplice-admin", tenancy.RoleAdmin, u.ID)
	e.invite(t, tenantID, "accomplice-publisher", tenancy.RolePublisher, u.ID)
	e.invite(t, tenantID, "accomplice-reader", tenancy.RoleReader, u.ID)
	e.invite(t, tenantID, "others-admin", tenancy.RoleAdmin, other.ID)
	e.invite(t, tenantID, "unattributed-admin", tenancy.RoleAdmin, "")

	rc, err := e.tenancy.ChangeMemberRole(ctx, tenantID, u.ID, tenancy.RolePublisher)
	if err != nil {
		t.Fatal(err)
	}
	if !rc.Changed || rc.InvitesRevoked != 1 {
		t.Fatalf("RoleChange = %+v, want 1 invite withdrawn (the admin invite)", rc)
	}
	want := []string{"accomplice-publisher", "accomplice-reader", "others-admin", "unattributed-admin"}
	if got := e.pendingLogins(t, tenantID); !slices.Equal(got, want) {
		t.Fatalf("pending invites = %v, want %v", got, want)
	}

	rc, err = e.tenancy.ChangeMemberRole(ctx, tenantID, u.ID, tenancy.RoleReader)
	if err != nil || rc.InvitesRevoked != 1 {
		t.Fatalf("demote to reader: %+v %v, want the publisher invite withdrawn", rc, err)
	}
	want = []string{"accomplice-reader", "others-admin", "unattributed-admin"}
	if got := e.pendingLogins(t, tenantID); !slices.Equal(got, want) {
		t.Fatalf("pending invites = %v, want %v", got, want)
	}

	// Promoting withdraws nothing.
	rc, err = e.tenancy.ChangeMemberRole(ctx, tenantID, u.ID, tenancy.RoleAdmin)
	if err != nil || rc.InvitesRevoked != 0 {
		t.Fatalf("promote: %+v %v", rc, err)
	}
	if got := e.pendingLogins(t, tenantID); !slices.Equal(got, want) {
		t.Fatalf("pending invites after promote = %v, want %v", got, want)
	}
}

// An invite's own tenant is the only one affected, and a consumed invite
// is history that stays.
func TestChangeMemberRole_InviteWithdrawalIsPerTenant(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()
	orgID, t1 := e.orgAndTenant(t)
	t2 := e.tenantIn(t, orgID)
	e.add(t, orgID, t1, "root@example.com", tenancy.RoleAdmin)
	u := e.add(t, orgID, t1, "inviter@example.com", tenancy.RoleAdmin)
	if _, err := e.tenancy.AddMember(ctx, tenancy.AddMemberParams{OrganizationID: orgID, TenantID: t2, Email: "inviter@example.com", Role: tenancy.RoleAdmin}); err != nil {
		t.Fatal(err)
	}

	e.invite(t, t1, "t1-admin", tenancy.RoleAdmin, u.ID)
	e.invite(t, t2, "t2-admin", tenancy.RoleAdmin, u.ID)
	consumed, err := e.tenancy.CreateInvite(ctx, t1, "consumed-admin", tenancy.RoleAdmin, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.tenancy.ConsumeInvite(ctx, consumed.ID); err != nil {
		t.Fatal(err)
	}

	rc, err := e.tenancy.ChangeMemberRole(ctx, t1, u.ID, tenancy.RoleReader)
	if err != nil || rc.InvitesRevoked != 1 {
		t.Fatalf("demote in tenant 1: %+v %v, want 1 invite withdrawn", rc, err)
	}
	if got := e.pendingLogins(t, t2); !slices.Equal(got, []string{"t2-admin"}) {
		t.Fatalf("tenant 2 invites = %v, want t2-admin kept", got)
	}
	var consumedRows int
	if err := e.db.NewRaw("SELECT count(*) FROM pending_invites WHERE id = ?", consumed.ID).Scan(ctx, &consumedRows); err != nil || consumedRows != 1 {
		t.Fatalf("consumed invite rows = %d, %v; want 1", consumedRows, err)
	}
}

// Removing an inviter withdraws all their invites in that tenant, whatever
// the role; other members', other tenants' and unattributed invites stay.
func TestRemoveMember_WithdrawsTheMembersInvites(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()
	orgID, t1 := e.orgAndTenant(t)
	t2 := e.tenantIn(t, orgID)
	e.add(t, orgID, t1, "root@example.com", tenancy.RoleAdmin)
	u := e.add(t, orgID, t1, "inviter@example.com", tenancy.RoleAdmin)
	if _, err := e.tenancy.AddMember(ctx, tenancy.AddMemberParams{OrganizationID: orgID, TenantID: t2, Email: "inviter@example.com", Role: tenancy.RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	e.add(t, orgID, t2, "t2-root@example.com", tenancy.RoleAdmin)
	other := e.add(t, orgID, t1, "other@example.com", tenancy.RoleAdmin)

	e.invite(t, t1, "gone-admin", tenancy.RoleAdmin, u.ID)
	e.invite(t, t1, "gone-reader", tenancy.RoleReader, u.ID)
	e.invite(t, t1, "others-reader", tenancy.RoleReader, other.ID)
	e.invite(t, t1, "unattributed-admin", tenancy.RoleAdmin, "")
	e.invite(t, t2, "t2-admin", tenancy.RoleAdmin, u.ID)

	res, err := e.tenancy.RemoveMember(ctx, t1, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res.InvitesRevoked != 2 || res.UserDeleted {
		t.Fatalf("removal = %+v, want 2 invites withdrawn and the user kept (still in tenant 2)", res)
	}
	if got, want := e.pendingLogins(t, t1), []string{"others-reader", "unattributed-admin"}; !slices.Equal(got, want) {
		t.Fatalf("tenant 1 invites = %v, want %v", got, want)
	}
	if got := e.pendingLogins(t, t2); !slices.Equal(got, []string{"t2-admin"}) {
		t.Fatalf("tenant 2 invites = %v, want t2-admin kept", got)
	}

	// Removing the last membership deletes the user, which would orphan
	// the remaining invite; it goes with the membership instead.
	res, err = e.tenancy.RemoveMember(ctx, t2, u.ID)
	if err != nil || !res.UserDeleted || res.InvitesRevoked != 1 {
		t.Fatalf("last removal = %+v %v, want the user deleted and 1 invite withdrawn", res, err)
	}
	if got := e.pendingLogins(t, t2); len(got) != 0 {
		t.Fatalf("tenant 2 invites = %v, want none", got)
	}
}

// The keep-org-roles variant withdraws invites the same way.
func TestRemoveMemberKeepingOrgRoles_WithdrawsTheMembersInvites(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()
	orgID, t1 := e.orgAndTenant(t)
	t2 := e.tenantIn(t, orgID)
	e.add(t, orgID, t1, "root@example.com", tenancy.RoleAdmin)
	u := e.add(t, orgID, t1, "inviter@example.com", tenancy.RoleAdmin)
	if _, err := e.tenancy.AddMember(ctx, tenancy.AddMemberParams{OrganizationID: orgID, TenantID: t2, Email: "inviter@example.com", Role: tenancy.RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	e.invite(t, t1, "gone-admin", tenancy.RoleAdmin, u.ID)

	res, err := e.tenancy.RemoveMemberKeepingOrgRoles(ctx, t1, u.ID)
	if err != nil || res.InvitesRevoked != 1 {
		t.Fatalf("removal = %+v %v, want 1 invite withdrawn", res, err)
	}
	if got := e.pendingLogins(t, t1); len(got) != 0 {
		t.Fatalf("tenant 1 invites = %v, want none", got)
	}
}
