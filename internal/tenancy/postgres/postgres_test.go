package postgres_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	"github.com/kurra-dev/kurra/internal/pagination"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

func connectAndMigrate(t *testing.T) (*orgpg.Store, *tenancypg.Store) {
	t.Helper()
	orgStore, tenancyStore, _ := connectAndMigrateDB(t)
	return orgStore, tenancyStore
}

func connectAndMigrateDB(t *testing.T) (*orgpg.Store, *tenancypg.Store, *bun.DB) {
	t.Helper()
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	rbacStore := rbacpg.New(database)
	return orgpg.New(database), tenancypg.New(database, rbacStore), database
}

// queryCounter counts the statements a *bun.DB runs.
type queryCounter struct{ n int }

func (c *queryCounter) BeforeQuery(ctx context.Context, _ *bun.QueryEvent) context.Context {
	return ctx
}
func (c *queryCounter) AfterQuery(context.Context, *bun.QueryEvent) { c.n++ }

// TestTenantCRUD exercises tenancy.Store's Update/Delete lifecycle and
// the slug-reuse-after-delete this plan's partial unique index exists
// for, mirroring internal/org/postgres's TestOrganizationCRUD.
func TestTenantCRUD(t *testing.T) {
	orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()

	organization, err := orgStore.CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	slug := uniqueSlug("tenant")
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Platform Team", slug)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}

	renamed, err := tenancyStore.UpdateTenant(ctx, tenant.ID, "Platform Team (renamed)")
	if err != nil {
		t.Fatalf("UpdateTenant: %v", err)
	}
	if renamed.Name != "Platform Team (renamed)" || renamed.Slug != slug {
		t.Fatalf("UpdateTenant: got %+v, want name updated, slug unchanged (%q)", renamed, slug)
	}

	if err := tenancyStore.DeleteTenant(ctx, tenant.ID); err != nil {
		t.Fatalf("DeleteTenant: %v", err)
	}
	if err := tenancyStore.DeleteTenant(ctx, tenant.ID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("DeleteTenant (already deleted): got %v, want tenancy.ErrNotFound", err)
	}
	if _, err := tenancyStore.GetTenant(ctx, tenant.ID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("GetTenant (deleted): got %v, want tenancy.ErrNotFound", err)
	}

	if _, err := tenancyStore.CreateTenant(ctx, organization.ID, "Platform Team II", slug); !errors.Is(err, tenancy.ErrSlugTaken) {
		t.Fatalf("CreateTenant (slug of a deleted tenant): got %v, want ErrSlugTaken", err)
	}
}

// TestListOrganizationsForUser confirms the member-scoped listing query:
// a user only ever sees organizations reachable through one of their own
// live tenant memberships.
func TestListOrganizationsForUser(t *testing.T) {
	orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()

	orgA, err := orgStore.CreateOrganization(ctx, "Org A")
	if err != nil {
		t.Fatalf("CreateOrganization A: %v", err)
	}
	orgB, err := orgStore.CreateOrganization(ctx, "Org B")
	if err != nil {
		t.Fatalf("CreateOrganization B: %v", err)
	}
	tenantA, err := tenancyStore.CreateTenant(ctx, orgA.ID, "Tenant A", uniqueSlug("tenant-a"))
	if err != nil {
		t.Fatalf("CreateTenant A: %v", err)
	}
	if _, err := tenancyStore.CreateTenant(ctx, orgB.ID, "Tenant B", uniqueSlug("tenant-b")); err != nil {
		t.Fatalf("CreateTenant B: %v", err)
	}

	user, err := tenancyStore.CreateUser(ctx, orgA.ID, "member@example.com")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if _, err := tenancyStore.AddMembership(ctx, user.ID, tenantA.ID, tenancy.RolePublisher); err != nil {
		t.Fatalf("AddMembership: %v", err)
	}

	orgPage, err := tenancyStore.ListOrganizationsForUser(ctx, user.ID, tenancy.OrganizationListFilter{})
	if err != nil {
		t.Fatalf("ListOrganizationsForUser: %v", err)
	}
	if len(orgPage.Records) != 1 || orgPage.Records[0].ID != orgA.ID {
		t.Fatalf("ListOrganizationsForUser: got %+v, want exactly [org A]", orgPage.Records)
	}

	if p, err := tenancyStore.ListOrganizationsForUser(ctx, "", tenancy.OrganizationListFilter{}); err != nil || p.Records != nil {
		t.Fatalf("ListOrganizationsForUser(\"\"): got (%+v, %v), want (nil, nil)", p.Records, err)
	}
}

// TestGetUserByEmail confirms the (tenant_id, email) reverse lookup
// createTenantSessionHandler's target-account check relies on.
func TestGetUserByEmail(t *testing.T) {
	orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()

	organization, err := orgStore.CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	if _, err := tenancyStore.CreateTenant(ctx, organization.ID, "Platform Team", uniqueSlug("tenant")); err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	user, err := tenancyStore.CreateUser(ctx, organization.ID, "person@example.com")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	got, err := tenancyStore.GetUserByEmail(ctx, organization.ID, "person@example.com")
	if err != nil {
		t.Fatalf("GetUserByEmail: %v", err)
	}
	if got.ID != user.ID {
		t.Fatalf("GetUserByEmail: got %+v, want %+v", got, user)
	}

	if _, err := tenancyStore.GetUserByEmail(ctx, organization.ID, "nobody@example.com"); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("GetUserByEmail (no match): got %v, want tenancy.ErrNotFound", err)
	}
}

// TestListOrgMembers confirms the org-wide "add an existing user"
// picker query: one entry per distinct email across the org's tenants
// (never a different org's, even for the same email), each carrying
// every tenant/role pair they hold, and a User row with no role
// assigned yet still shows up (role "") rather than being dropped.
func TestListOrgMembers(t *testing.T) {
	orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()
	const email = "person@example.com"

	orgA, err := orgStore.CreateOrganization(ctx, "Org A")
	if err != nil {
		t.Fatalf("CreateOrganization A: %v", err)
	}
	orgB, err := orgStore.CreateOrganization(ctx, "Org B")
	if err != nil {
		t.Fatalf("CreateOrganization B: %v", err)
	}

	tenantA1, err := tenancyStore.CreateTenant(ctx, orgA.ID, "Platform Team", uniqueSlug("tenant-a1"))
	if err != nil {
		t.Fatalf("CreateTenant A1: %v", err)
	}
	tenantA2, err := tenancyStore.CreateTenant(ctx, orgA.ID, "Data Team", uniqueSlug("tenant-a2"))
	if err != nil {
		t.Fatalf("CreateTenant A2: %v", err)
	}
	tenantB, err := tenancyStore.CreateTenant(ctx, orgB.ID, "Team B", uniqueSlug("tenant-b"))
	if err != nil {
		t.Fatalf("CreateTenant B: %v", err)
	}

	// A User row is organization-scoped now (one per (organization_id,
	// email), see tenancy.User's doc) — a person sharing one tenant's
	// membership with another tenant in the same org is modeled as one
	// User row with two Membership rows, not two separate User rows. So
	// unlike before this redesign, CreateUser is called ONCE per org+email
	// here; AddMembership is what grants access to each tenant, and the
	// same UserID is expected to repeat across every OrgMemberTenant entry
	// it holds.
	userA, err := tenancyStore.CreateUser(ctx, orgA.ID, email)
	if err != nil {
		t.Fatalf("CreateUser A: %v", err)
	}
	if _, err := tenancyStore.AddMembership(ctx, userA.ID, tenantA1.ID, tenancy.RoleAdmin); err != nil {
		t.Fatalf("AddMembership A1: %v", err)
	}
	if _, err := tenancyStore.AddMembership(ctx, userA.ID, tenantA2.ID, tenancy.RolePublisher); err != nil {
		t.Fatalf("AddMembership A2: %v", err)
	}
	// A User row created but never given any membership — must still
	// surface, with zero Tenants, same "don't drop them" convention as
	// before, just expressed at the whole-member level now rather than
	// per-tenant (a User row is no longer per-tenant to begin with).
	if _, err := tenancyStore.CreateUser(ctx, orgA.ID, "unassigned@example.com"); err != nil {
		t.Fatalf("CreateUser (unassigned): %v", err)
	}
	// Same email, but a different organization entirely — must never
	// leak into orgA's member list.
	userB, err := tenancyStore.CreateUser(ctx, orgB.ID, email)
	if err != nil {
		t.Fatalf("CreateUser B: %v", err)
	}
	if _, err := tenancyStore.AddMembership(ctx, userB.ID, tenantB.ID, tenancy.RolePublisher); err != nil {
		t.Fatalf("AddMembership B: %v", err)
	}

	members, err := tenancyStore.ListOrgMembers(ctx, orgA.ID)
	if err != nil {
		t.Fatalf("ListOrgMembers: %v", err)
	}
	if len(members) != 2 {
		t.Fatalf("ListOrgMembers: got %+v, want exactly two members (userA + the unassigned one)", members)
	}
	var member *tenancy.OrgMember
	for i := range members {
		if members[i].Email == email {
			member = &members[i]
		}
		// A member with no tenant yet is an empty list, never null in JSON.
		if members[i].Email == "unassigned@example.com" && (members[i].Tenants == nil || len(members[i].Tenants) != 0) {
			t.Fatalf("ListOrgMembers: unassigned member's tenants = %#v, want an empty list", members[i].Tenants)
		}
	}
	if member == nil {
		t.Fatalf("ListOrgMembers: got %+v, want a member with email %q", members, email)
	}
	if len(member.Tenants) != 2 {
		t.Fatalf("ListOrgMembers: got %+v, want exactly orgA's 2 tenants, not orgB's", member.Tenants)
	}
	byTenant := map[string]tenancy.OrgMemberTenant{}
	for _, mt := range member.Tenants {
		byTenant[mt.TenantID] = mt
		// A User row is organization-scoped: the same UserID must repeat
		// across every tenant this member holds within the org.
		if mt.UserID != userA.ID {
			t.Fatalf("ListOrgMembers: tenant %s has UserID %q, want %q (same User shared across tenants)", mt.TenantID, mt.UserID, userA.ID)
		}
	}
	if byTenant[tenantA1.ID].Role != tenancy.RoleAdmin {
		t.Fatalf("ListOrgMembers: tenantA1 role = %q, want admin", byTenant[tenantA1.ID].Role)
	}
	if byTenant[tenantA2.ID].Role != tenancy.RolePublisher {
		t.Fatalf("ListOrgMembers: tenantA2 role = %q, want publisher", byTenant[tenantA2.ID].Role)
	}

	if members, err := tenancyStore.ListOrgMembers(ctx, orgB.ID); err != nil || len(members) != 1 || len(members[0].Tenants) != 1 || members[0].Tenants[0].UserID != userB.ID {
		t.Fatalf("ListOrgMembers(orgB): got (%+v, %v), want exactly one member with orgB's 1 tenant and UserID %q", members, err, userB.ID)
	}
}

func TestListTenantsForOrg(t *testing.T) {
	orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()

	orgA, err := orgStore.CreateOrganization(ctx, "Org A")
	if err != nil {
		t.Fatalf("CreateOrganization A: %v", err)
	}
	orgB, err := orgStore.CreateOrganization(ctx, "Org B")
	if err != nil {
		t.Fatalf("CreateOrganization B: %v", err)
	}

	tenantA1, err := tenancyStore.CreateTenant(ctx, orgA.ID, "Platform Team", uniqueSlug("tenant-a1"))
	if err != nil {
		t.Fatalf("CreateTenant A1: %v", err)
	}
	tenantA2, err := tenancyStore.CreateTenant(ctx, orgA.ID, "Data Team", uniqueSlug("tenant-a2"))
	if err != nil {
		t.Fatalf("CreateTenant A2: %v", err)
	}
	if _, err := tenancyStore.CreateTenant(ctx, orgB.ID, "Team B", uniqueSlug("tenant-b")); err != nil {
		t.Fatalf("CreateTenant B: %v", err)
	}

	tenantPage, err := tenancyStore.ListTenantsForOrg(ctx, orgA.ID, tenancy.TenantListFilter{})
	if err != nil {
		t.Fatalf("ListTenantsForOrg: %v", err)
	}
	// Ordered by name ASC: "Data Team" < "Platform Team". No user/email
	// join, unlike ListSwitchableTenants — every tenant in the org is
	// returned regardless of who has an account in it.
	if len(tenantPage.Records) != 2 || tenantPage.Records[0].ID != tenantA2.ID || tenantPage.Records[1].ID != tenantA1.ID {
		t.Fatalf("ListTenantsForOrg: got %+v, want [tenantA2, tenantA1] in that order", tenantPage.Records)
	}

	if err := tenancyStore.DeleteTenant(ctx, tenantA2.ID); err != nil {
		t.Fatalf("DeleteTenant: %v", err)
	}
	if p, err := tenancyStore.ListTenantsForOrg(ctx, orgA.ID, tenancy.TenantListFilter{}); err != nil || len(p.Records) != 1 || p.Records[0].ID != tenantA1.ID {
		t.Fatalf("ListTenantsForOrg (after soft-delete): got (%+v, %v), want ([tenantA1], nil)", p.Records, err)
	}
}

// TestListUsers_Pagination confirms ListUsers's keyset cursor walks a
// tenant's users without gaps or duplicates across page boundaries, and
// that a garbage cursor is rejected as ErrInvalidCursor.
func TestListUsers_Pagination(t *testing.T) {
	orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()

	organization, err := orgStore.CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Platform Team", uniqueSlug("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}

	if page, err := tenancyStore.ListUsers(ctx, tenant.ID, tenancy.UserListFilter{}); err != nil || len(page.Records) != 0 {
		t.Fatalf("ListUsers (empty tenant): got (%+v, %v), want (empty, nil)", page, err)
	}

	const n = 5
	created := make([]string, n)
	for i := range n {
		u, err := tenancyStore.CreateUser(ctx, organization.ID, "person"+strconv.Itoa(i)+"@example.com")
		if err != nil {
			t.Fatalf("CreateUser %d: %v", i, err)
		}
		// ListUsers is tenant-scoped via the memberships join (a User row
		// is organization-scoped now, not reachable through tenant_id
		// directly) — a bare CreateUser with no membership wouldn't show
		// up in this tenant's page at all.
		if _, err := tenancyStore.AddMembership(ctx, u.ID, tenant.ID, tenancy.RolePublisher); err != nil {
			t.Fatalf("AddMembership %d: %v", i, err)
		}
		created[i] = u.ID
	}

	var walked []string
	cursor := ""
	for page := 0; ; page++ {
		got, err := tenancyStore.ListUsers(ctx, tenant.ID, tenancy.UserListFilter{Cursor: cursor, Limit: 2})
		if err != nil {
			t.Fatalf("ListUsers page %d: %v", page, err)
		}
		if len(got.Records) == 0 && got.HasMore {
			t.Fatalf("ListUsers page %d: empty page with HasMore=true", page)
		}
		for _, u := range got.Records {
			walked = append(walked, u.ID)
		}
		if !got.HasMore {
			break
		}
		cursor = got.NextCursor
		if page > n {
			t.Fatalf("ListUsers: walked more pages than users exist — cursor isn't advancing")
		}
	}

	if len(walked) != n {
		t.Fatalf("walked %d users across pages, want %d: %v", len(walked), n, walked)
	}
	seen := make(map[string]bool, n)
	for _, id := range walked {
		if seen[id] {
			t.Fatalf("user %q appeared twice across pages — keyset cursor produced a duplicate", id)
		}
		seen[id] = true
	}
	for _, id := range created {
		if !seen[id] {
			t.Fatalf("user %q created but never returned by any page", id)
		}
	}

	if _, err := tenancyStore.ListUsers(ctx, tenant.ID, tenancy.UserListFilter{Cursor: "not-a-valid-cursor"}); !errors.Is(err, pagination.ErrInvalidCursor) {
		t.Fatalf("ListUsers (garbage cursor): got %v, want pagination.ErrInvalidCursor", err)
	}
}

// TestListUsers_RolesInConstantQueries confirms ListUsers returns each
// user's role with the page, in the same number of statements however
// many users the page holds.
func TestListUsers_RolesInConstantQueries(t *testing.T) {
	orgStore, tenancyStore, database := connectAndMigrateDB(t)
	ctx := context.Background()

	organization, err := orgStore.CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Platform Team", uniqueSlug("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}

	want := map[string]tenancy.Role{}
	add := func(i int, role tenancy.Role) {
		t.Helper()
		u, err := tenancyStore.CreateUser(ctx, organization.ID, "member"+strconv.Itoa(i)+"@example.com")
		if err != nil {
			t.Fatalf("CreateUser %d: %v", i, err)
		}
		if _, err := tenancyStore.AddMembership(ctx, u.ID, tenant.ID, role); err != nil {
			t.Fatalf("AddMembership %d: %v", i, err)
		}
		want[u.ID] = role
	}

	// statements runs one full-tenant ListUsers and reports how many
	// statements it took, checking every user's role came back with it.
	statements := func() int {
		t.Helper()
		counter := &queryCounter{}
		database.AddQueryHook(counter)
		page, err := tenancyStore.ListUsers(ctx, tenant.ID, tenancy.UserListFilter{Limit: pagination.MaxLimit})
		if err != nil {
			t.Fatalf("ListUsers: %v", err)
		}
		if len(page.Records) != len(want) {
			t.Fatalf("ListUsers returned %d users, want %d", len(page.Records), len(want))
		}
		for _, u := range page.Records {
			if got := page.Roles[u.ID]; got != want[u.ID] {
				t.Fatalf("role of %s = %q, want %q", u.ID, got, want[u.ID])
			}
		}
		return counter.n
	}

	add(0, tenancy.RoleAdmin)
	add(1, tenancy.RolePublisher)
	small := statements()
	for i := 2; i < 12; i++ {
		add(i, tenancy.RolePublisher)
	}
	if large := statements(); large != small {
		t.Fatalf("ListUsers ran %d statements for 12 users, %d for 2: want a constant count", large, small)
	}
}

// TestCreateInvite_DuplicatePending confirms
// pending_invites_tenant_login_pending_idx surfaces as
// tenancy.ErrInviteAlreadyPending, and that it's scoped per-tenant (the
// same login can be invited into two different tenants at once) and
// case-insensitive.
func TestCreateInvite_DuplicatePending(t *testing.T) {
	orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()

	organization, err := orgStore.CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenantA, err := tenancyStore.CreateTenant(ctx, organization.ID, "Team A", uniqueSlug("tenant-a"))
	if err != nil {
		t.Fatalf("CreateTenant A: %v", err)
	}
	tenantB, err := tenancyStore.CreateTenant(ctx, organization.ID, "Team B", uniqueSlug("tenant-b"))
	if err != nil {
		t.Fatalf("CreateTenant B: %v", err)
	}

	login := uniqueSlug("octocat")
	if _, err := tenancyStore.CreateInvite(ctx, tenantA.ID, login, tenancy.RolePublisher, ""); err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}
	if _, err := tenancyStore.CreateInvite(ctx, tenantA.ID, strings.ToUpper(login), tenancy.RolePublisher, ""); !errors.Is(err, tenancy.ErrInviteAlreadyPending) {
		t.Fatalf("CreateInvite (case-insensitive duplicate): got %v, want tenancy.ErrInviteAlreadyPending", err)
	}
	if _, err := tenancyStore.CreateInvite(ctx, tenantB.ID, login, tenancy.RolePublisher, ""); err != nil {
		t.Fatalf("CreateInvite (same login, different tenant): got %v, want nil", err)
	}
}

// TestInvite_ListFindRevoke exercises the invite lifecycle:
// ListInvites only ever returns live (unconsumed) rows, a revoked invite
// disappears from both ListInvites and FindPendingInviteByLogin (and can
// be re-created afterward, since revoke deletes rather than soft-marks),
// and FindPendingInviteByLogin is case-insensitive.
func TestInvite_ListFindRevoke(t *testing.T) {
	orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()

	organization, err := orgStore.CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Platform Team", uniqueSlug("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	inviter, err := tenancyStore.CreateUser(ctx, organization.ID, "admin@example.com")
	if err != nil {
		t.Fatalf("CreateUser (inviter): %v", err)
	}

	login := uniqueSlug("octocat")
	invite, err := tenancyStore.CreateInvite(ctx, tenant.ID, login, tenancy.RolePublisher, inviter.ID)
	if err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}
	if invite.Role != tenancy.RolePublisher || invite.GitHubLogin != login || invite.InvitedBy != inviter.ID {
		t.Fatalf("CreateInvite: got %+v, want role=publisher login=%s invited_by=%s", invite, login, inviter.ID)
	}

	if page, err := tenancyStore.ListInvites(ctx, tenant.ID); err != nil || len(page) != 1 || page[0].ID != invite.ID {
		t.Fatalf("ListInvites: got (%+v, %v), want [invite]", page, err)
	}

	found, err := tenancyStore.FindPendingInviteByLogin(ctx, strings.ToUpper(login))
	if err != nil {
		t.Fatalf("FindPendingInviteByLogin (case-insensitive): %v", err)
	}
	if found.ID != invite.ID || found.Role != tenancy.RolePublisher {
		t.Fatalf("FindPendingInviteByLogin: got %+v, want id=%s role=publisher", found, invite.ID)
	}

	if err := tenancyStore.RevokeInvite(ctx, tenant.ID, invite.ID); err != nil {
		t.Fatalf("RevokeInvite: %v", err)
	}
	if err := tenancyStore.RevokeInvite(ctx, tenant.ID, invite.ID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("RevokeInvite (already revoked): got %v, want tenancy.ErrNotFound", err)
	}
	if _, err := tenancyStore.FindPendingInviteByLogin(ctx, login); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("FindPendingInviteByLogin (revoked): got %v, want tenancy.ErrNotFound", err)
	}
	if page, err := tenancyStore.ListInvites(ctx, tenant.ID); err != nil || len(page) != 0 {
		t.Fatalf("ListInvites (revoked): got (%+v, %v), want (empty, nil)", page, err)
	}

	if _, err := tenancyStore.CreateInvite(ctx, tenant.ID, login, tenancy.RoleAdmin, inviter.ID); err != nil {
		t.Fatalf("CreateInvite (re-invite after revoke): %v", err)
	}
}

// An invite keeps the GitHub id its login resolved to, through every read, and
// one made without it reads back with none.
func TestInvite_KeepsTheGitHubUserID(t *testing.T) {
	orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()

	organization, err := orgStore.CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Platform Team", uniqueSlug("tenant"))
	if err != nil {
		t.Fatal(err)
	}

	bound, unbound := uniqueSlug("bound"), uniqueSlug("unbound")
	inv, err := tenancyStore.CreateInvite(ctx, tenant.ID, bound, tenancy.RolePublisher, "", tenancy.WithGitHubUserID("583231"))
	if err != nil || inv.GitHubUserID != "583231" {
		t.Fatalf("CreateInvite = %+v, %v; want the id kept", inv, err)
	}
	if _, err := tenancyStore.CreateInvite(ctx, tenant.ID, unbound, tenancy.RolePublisher, ""); err != nil {
		t.Fatal(err)
	}

	found, err := tenancyStore.FindPendingInviteByLogin(ctx, bound)
	if err != nil || found.GitHubUserID != "583231" {
		t.Fatalf("FindPendingInviteByLogin = %+v, %v", found, err)
	}
	listed, err := tenancyStore.ListPendingInvitesByLogin(ctx, bound)
	if err != nil || len(listed) != 1 || listed[0].GitHubUserID != "583231" {
		t.Fatalf("ListPendingInvitesByLogin = %+v, %v", listed, err)
	}
	if page, err := tenancyStore.ListInvites(ctx, tenant.ID); err != nil || len(page) != 2 {
		t.Fatalf("ListInvites = %+v, %v", page, err)
	} else {
		for _, p := range page {
			if (p.GitHubLogin == bound) != (p.GitHubUserID == "583231") || (p.GitHubLogin == unbound && p.GitHubUserID != "") {
				t.Fatalf("ListInvites row %+v has the wrong id", p)
			}
		}
	}
}

// TestFindPendingInviteByLogin_Expired confirms an expired invite is
// indistinguishable from "no invite" to FindPendingInviteByLogin, even
// though it's still a live (unconsumed) row for ListInvites — expiry is
// filtered in the query, not the unique index.
func TestFindPendingInviteByLogin_Expired(t *testing.T) {
	orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()

	organization, err := orgStore.CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Platform Team", uniqueSlug("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}

	login := uniqueSlug("octocat")
	invite, err := tenancyStore.CreateInvite(ctx, tenant.ID, login, tenancy.RolePublisher, "")
	if err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}

	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect (backdate expiry): %v", err)
	}
	defer database.Close()
	if _, err := database.NewUpdate().Table("pending_invites").
		Set("expires_at = now() - interval '1 minute'").
		Where("id = ?", invite.ID).
		Exec(ctx); err != nil {
		t.Fatalf("backdate expires_at: %v", err)
	}

	if _, err := tenancyStore.FindPendingInviteByLogin(ctx, login); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("FindPendingInviteByLogin (expired): got %v, want tenancy.ErrNotFound", err)
	}
	if page, err := tenancyStore.ListInvites(ctx, tenant.ID); err != nil || len(page) != 1 {
		t.Fatalf("ListInvites (expired but unconsumed): got (%+v, %v), want [invite]", page, err)
	}
}

// TestListPendingInvitesByLogin confirms the login's live invites come back
// across organizations, oldest first and case-insensitively, and that a
// revoked or consumed one does not.
func TestListPendingInvitesByLogin(t *testing.T) {
	orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()

	login := uniqueSlug("octocat")
	var ids []string
	for _, name := range []string{"Acme", "Globex", "Initech"} {
		organization, err := orgStore.CreateOrganization(ctx, name)
		if err != nil {
			t.Fatalf("CreateOrganization: %v", err)
		}
		tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Platform", uniqueSlug("tenant"))
		if err != nil {
			t.Fatalf("CreateTenant: %v", err)
		}
		invite, err := tenancyStore.CreateInvite(ctx, tenant.ID, login, tenancy.RolePublisher, "")
		if err != nil {
			t.Fatalf("CreateInvite: %v", err)
		}
		ids = append(ids, invite.ID)
	}
	if err := tenancyStore.ConsumeInvite(ctx, ids[1]); err != nil {
		t.Fatalf("ConsumeInvite: %v", err)
	}

	got, err := tenancyStore.ListPendingInvitesByLogin(ctx, strings.ToUpper(login))
	if err != nil {
		t.Fatalf("ListPendingInvitesByLogin: %v", err)
	}
	if len(got) != 2 || got[0].ID != ids[0] || got[1].ID != ids[2] || got[0].Role != tenancy.RolePublisher {
		t.Fatalf("got %+v, want invites %s then %s as publisher", got, ids[0], ids[2])
	}

	none, err := tenancyStore.ListPendingInvitesByLogin(ctx, uniqueSlug("nobody"))
	if err != nil || len(none) != 0 {
		t.Fatalf("no invites: got (%+v, %v), want empty", none, err)
	}
}

func uniqueSlug(prefix string) string {
	return prefix + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}
