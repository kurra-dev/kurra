package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/auth"
	authpg "github.com/kurra-dev/kurra/internal/auth/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	"github.com/kurra-dev/kurra/internal/pagination"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	sessionpg "github.com/kurra-dev/kurra/internal/session/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

type membersEnv struct {
	db       *bun.DB
	org      *orgpg.Store
	tenancy  *tenancypg.Store
	tokens   *authpg.Store
	sessions *sessionpg.Store
}

func newMembersEnv(t *testing.T) *membersEnv {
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
	return &membersEnv{
		db:       database,
		org:      orgpg.New(database),
		tenancy:  tenancypg.New(database, rbacStore),
		tokens:   authpg.New(database, rbacStore),
		sessions: sessionpg.New(database),
	}
}

// orgAndTenant creates an organization with one tenant.
func (e *membersEnv) orgAndTenant(t *testing.T) (orgID, tenantID string) {
	t.Helper()
	ctx := context.Background()
	o, err := e.org.CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tn, err := e.tenancy.CreateTenant(ctx, o.ID, "Platform", uniqueSlug("t"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	return o.ID, tn.ID
}

func (e *membersEnv) tenantIn(t *testing.T, orgID string) string {
	t.Helper()
	tn, err := e.tenancy.CreateTenant(context.Background(), orgID, "Other", uniqueSlug("t"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	return tn.ID
}

func (e *membersEnv) add(t *testing.T, orgID, tenantID, email string, role tenancy.Role) tenancy.User {
	t.Helper()
	u, err := e.tenancy.AddMember(context.Background(), tenancy.AddMemberParams{
		OrganizationID: orgID, TenantID: tenantID, Email: email, Role: role,
	})
	if err != nil {
		t.Fatalf("AddMember(%s): %v", email, err)
	}
	return u
}

func (e *membersEnv) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := e.db.NewRaw(q, args...).Exec(context.Background()); err != nil {
		t.Fatalf("exec %q: %v", q, err)
	}
}

func (e *membersEnv) session(t *testing.T, userID, tenantID string) string {
	t.Helper()
	_, s, err := e.sessions.Create(context.Background(), userID, tenantID, "ua", "1.2.3.4", time.Hour, time.Hour, time.Time{})
	if err != nil {
		t.Fatalf("session Create: %v", err)
	}
	return s.ID
}

func (e *membersEnv) token(t *testing.T, tenantID, name string, role tenancy.Role, userID string) string {
	t.Helper()
	tok, err := e.tokens.CreateToken(context.Background(), tenantID, name, role, userID)
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}
	return tok.ID
}

func emails(ms []tenancy.Member) []string {
	out := make([]string, len(ms))
	for i, m := range ms {
		out[i] = m.Email
	}
	return out
}

func listAll(t *testing.T, e *membersEnv, tenantID string, f tenancy.MemberListFilter) []tenancy.Member {
	t.Helper()
	f.All = true
	page, err := e.tenancy.ListMembers(context.Background(), tenantID, f)
	if err != nil {
		t.Fatalf("ListMembers: %v", err)
	}
	return page.Records
}

func TestListMembers_FiltersTotalsAndFigures(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()
	orgID, tenantID := e.orgAndTenant(t)

	alice := e.add(t, orgID, tenantID, "alice@example.com", tenancy.RoleAdmin)
	bob := e.add(t, orgID, tenantID, "bob_smith@example.com", tenancy.RolePublisher)
	carol := e.add(t, orgID, tenantID, "carol@example.com", tenancy.RoleReader)
	e.add(t, orgID, tenantID, "100%@example.com", tenancy.RoleReader)

	// Figures: alice has two live sessions and one revoked; bob a live
	// token and a revoked one; carol an old session.
	e.session(t, alice.ID, tenantID)
	e.session(t, alice.ID, tenantID)
	revoked := e.session(t, alice.ID, tenantID)
	if err := e.sessions.RevokeByID(ctx, revoked); err != nil {
		t.Fatal(err)
	}
	e.token(t, tenantID, "live", tenancy.RolePublisher, bob.ID)
	deadTok := e.token(t, tenantID, "dead", tenancy.RolePublisher, bob.ID)
	if err := e.tokens.RevokeToken(ctx, tenantID, deadTok); err != nil {
		t.Fatal(err)
	}
	cs := e.session(t, carol.ID, tenantID)
	e.exec(t, "UPDATE sessions SET last_seen_at = now() - interval '90 days' WHERE id = ?", cs)

	// A sign-in identity for alice.
	e.exec(t, `INSERT INTO github_identities (external_subject, tenancy_user_id, organization_id, external_login, name)
VALUES (?, ?, ?, 'alice-gh', 'Alice A')`, uniqueSlug("sub"), alice.ID, orgID)

	all := listAll(t, e, tenantID, tenancy.MemberListFilter{Sort: tenancy.MemberSortEmail})
	if got, want := emails(all), []string{"100%@example.com", "alice@example.com", "bob_smith@example.com", "carol@example.com"}; !slices.Equal(got, want) {
		t.Fatalf("emails = %v, want %v", got, want)
	}
	byEmail := map[string]tenancy.Member{}
	for _, m := range all {
		byEmail[m.Email] = m
	}
	a := byEmail["alice@example.com"]
	if a.SessionCount != 2 || a.TokenCount != 0 || a.Role != tenancy.RoleAdmin || a.LastActiveAt == nil || a.LastLoginAt == nil {
		t.Errorf("alice figures = %+v", a)
	}
	if !slices.Equal(a.AuthProviders, []string{"github"}) || a.DisplayName != "Alice A" || a.Login != "alice-gh" || a.Status != tenancy.MemberStatusActive {
		t.Errorf("alice identity = %+v", a)
	}
	b := byEmail["bob_smith@example.com"]
	if b.TokenCount != 1 || b.SessionCount != 0 || b.LastActiveAt != nil || b.Status != tenancy.MemberStatusPending || len(b.AuthProviders) != 0 {
		t.Errorf("bob figures = %+v", b)
	}

	cases := []struct {
		name   string
		filter tenancy.MemberListFilter
		want   []string
	}{
		{"q literal percent", tenancy.MemberListFilter{Q: "%"}, []string{"100%@example.com"}},
		{"q literal underscore", tenancy.MemberListFilter{Q: "_s"}, []string{"bob_smith@example.com"}},
		{"q case-insensitive", tenancy.MemberListFilter{Q: "ALICE"}, []string{"alice@example.com"}},
		{"role", tenancy.MemberListFilter{Roles: []string{"admin", "publisher"}}, []string{"alice@example.com", "bob_smith@example.com"}},
		{"activity active", tenancy.MemberListFilter{Activity: []string{tenancy.ActivityActive30d}}, []string{"alice@example.com"}},
		{"activity inactive", tenancy.MemberListFilter{Activity: []string{tenancy.ActivityInactive}}, []string{"carol@example.com"}},
		{"activity never", tenancy.MemberListFilter{Activity: []string{tenancy.ActivityNever}}, []string{"100%@example.com", "bob_smith@example.com"}},
		{"combined", tenancy.MemberListFilter{Roles: []string{"reader"}, Activity: []string{tenancy.ActivityNever}}, []string{"100%@example.com"}},
	}
	for _, tc := range cases {
		tc.filter.Sort = tenancy.MemberSortEmail
		got := emails(listAll(t, e, tenantID, tc.filter))
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}

	// Total counts the filtered set regardless of the page.
	page, err := e.tenancy.ListMembers(ctx, tenantID, tenancy.MemberListFilter{Roles: []string{"reader"}, Limit: 1, Sort: tenancy.MemberSortEmail})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 || len(page.Records) != 1 || !page.HasMore || page.NextCursor == "" {
		t.Errorf("page = total %d len %d hasMore %v cursor %q", page.Total, len(page.Records), page.HasMore, page.NextCursor)
	}
}

// CountMembers counts what an unfiltered ListMembers lists, for this tenant only.
func TestCountMembers_MatchesTheUnfilteredList(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()
	orgID, tenantID := e.orgAndTenant(t)
	_, elsewhere := e.orgAndTenant(t)

	count := func(tenant string) int {
		t.Helper()
		n, err := e.tenancy.CountMembers(ctx, tenant)
		if err != nil {
			t.Fatalf("CountMembers: %v", err)
		}
		if listed := len(listAll(t, e, tenant, tenancy.MemberListFilter{})); n != listed {
			t.Fatalf("CountMembers = %d but ListMembers lists %d", n, listed)
		}
		return n
	}

	if n := count(tenantID); n != 0 {
		t.Fatalf("empty tenant counts %d", n)
	}
	e.add(t, orgID, tenantID, "a@example.com", tenancy.RoleAdmin)
	e.add(t, orgID, tenantID, "b@example.com", tenancy.RoleReader)
	e.add(t, orgID, elsewhere, "c@example.com", tenancy.RoleReader)
	if n := count(tenantID); n != 2 {
		t.Fatalf("count = %d, want 2", n)
	}
	if n := count(elsewhere); n != 1 {
		t.Fatalf("the other tenant counts %d, want 1", n)
	}
}

func TestListMembers_LastActiveOrdersNullsLast(t *testing.T) {
	e := newMembersEnv(t)
	orgID, tenantID := e.orgAndTenant(t)
	u1 := e.add(t, orgID, tenantID, "a@example.com", tenancy.RolePublisher)
	u2 := e.add(t, orgID, tenantID, "b@example.com", tenancy.RolePublisher)
	e.add(t, orgID, tenantID, "c@example.com", tenancy.RolePublisher)
	e.add(t, orgID, tenantID, "d@example.com", tenancy.RolePublisher)

	s1 := e.session(t, u1.ID, tenantID)
	e.exec(t, "UPDATE sessions SET last_seen_at = now() - interval '2 days' WHERE id = ?", s1)
	// u2's activity is a token use, newer than u1's session.
	tok := e.token(t, tenantID, "t", tenancy.RolePublisher, u2.ID)
	e.exec(t, "UPDATE api_tokens SET last_used_at = now() - interval '1 day' WHERE id = ?", tok)

	desc := listAll(t, e, tenantID, tenancy.MemberListFilter{Sort: tenancy.MemberSortLastActive})
	if desc[0].Email != "b@example.com" || desc[1].Email != "a@example.com" || desc[2].LastActiveAt != nil || desc[3].LastActiveAt != nil {
		t.Errorf("desc = %v, want b, a, then the never-active members", emails(desc))
	}
	if desc[2].ID > desc[3].ID {
		t.Errorf("never-active members are not in id order: %s then %s", desc[2].ID, desc[3].ID)
	}
	asc := listAll(t, e, tenantID, tenancy.MemberListFilter{Sort: tenancy.MemberSortLastActive, Dir: tenancy.SortAsc})
	if asc[0].Email != "a@example.com" || asc[1].Email != "b@example.com" || asc[2].LastActiveAt != nil || asc[3].LastActiveAt != nil {
		t.Errorf("asc = %v, want a, b, then the never-active members", emails(asc))
	}
}

func TestListMembers_KeysetPagingIsStableForEverySort(t *testing.T) {
	e := newMembersEnv(t)
	orgID, tenantID := e.orgAndTenant(t)

	roles := []tenancy.Role{tenancy.RolePublisher, tenancy.RoleReader, tenancy.RoleAdmin, tenancy.RoleAuditor}
	var ids []string
	for i := range 11 {
		u := e.add(t, orgID, tenantID, fmt.Sprintf("user%02d@example.com", i), roles[i%len(roles)])
		ids = append(ids, u.ID)
	}
	// Ties on last_active_at (same instant) and a spread of NULLs.
	for i, id := range ids[:6] {
		s := e.session(t, id, tenantID)
		if i < 4 {
			e.exec(t, "UPDATE sessions SET last_seen_at = '2026-01-01T00:00:00Z' WHERE id = ?", s)
		} else {
			e.exec(t, "UPDATE sessions SET last_seen_at = ? WHERE id = ?", time.Date(2026, 1, 1+i, 0, 0, 0, 123456000, time.UTC), s)
		}
	}
	// Ties on created_at.
	e.exec(t, `UPDATE users SET created_at = '2026-02-02T00:00:00Z' WHERE id IN (?)`, bun.In(ids[:7]))

	for _, sort := range tenancy.MemberSorts {
		for _, dir := range []string{tenancy.SortAsc, tenancy.SortDesc} {
			full := listAll(t, e, tenantID, tenancy.MemberListFilter{Sort: sort, Dir: dir})
			if len(full) != len(ids) {
				t.Fatalf("%s %s: full list has %d, want %d", sort, dir, len(full), len(ids))
			}
			for _, size := range []int{1, 3, 4} {
				var got []string
				cursor := ""
				for pages := 0; ; pages++ {
					if pages > 50 {
						t.Fatalf("%s %s size %d: paging does not terminate", sort, dir, size)
					}
					page, err := e.tenancy.ListMembers(context.Background(), tenantID, tenancy.MemberListFilter{
						Sort: sort, Dir: dir, Limit: size, Cursor: cursor,
					})
					if err != nil {
						t.Fatalf("%s %s size %d: %v", sort, dir, size, err)
					}
					if page.Total != len(ids) {
						t.Fatalf("%s %s: total = %d", sort, dir, page.Total)
					}
					got = append(got, emails(page.Records)...)
					if !page.HasMore {
						break
					}
					cursor = page.NextCursor
				}
				if !slices.Equal(got, emails(full)) {
					t.Errorf("%s %s size %d: paged order\n %v\n differs from full order\n %v", sort, dir, size, got, emails(full))
				}
			}
		}
	}

	// A cursor is bound to the sort and direction that issued it.
	page, err := e.tenancy.ListMembers(context.Background(), tenantID, tenancy.MemberListFilter{Sort: tenancy.MemberSortEmail, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []tenancy.MemberListFilter{
		{Sort: tenancy.MemberSortRole, Cursor: page.NextCursor},
		{Sort: tenancy.MemberSortEmail, Dir: tenancy.SortDesc, Cursor: page.NextCursor},
		{Cursor: "garbage"},
	} {
		if _, err := e.tenancy.ListMembers(context.Background(), tenantID, f); !errors.Is(err, pagination.ErrInvalidCursor) {
			t.Errorf("filter %+v: err = %v, want ErrInvalidCursor", f, err)
		}
	}
}

func TestListMembers_OnlyThisTenantsFigures(t *testing.T) {
	e := newMembersEnv(t)
	orgID, t1 := e.orgAndTenant(t)
	t2 := e.tenantIn(t, orgID)
	u := e.add(t, orgID, t1, "both@example.com", tenancy.RolePublisher)
	if _, err := e.tenancy.AddMember(context.Background(), tenancy.AddMemberParams{OrganizationID: orgID, TenantID: t2, Email: "both@example.com", Role: tenancy.RoleReader}); err != nil {
		t.Fatal(err)
	}
	e.session(t, u.ID, t2)
	e.token(t, t2, "other", tenancy.RoleReader, u.ID)

	m := listAll(t, e, t1, tenancy.MemberListFilter{})
	if len(m) != 1 || m[0].SessionCount != 0 || m[0].TokenCount != 0 || m[0].LastActiveAt != nil || m[0].Role != tenancy.RolePublisher {
		t.Fatalf("tenant 1 member = %+v, want no figures from tenant 2", m)
	}
}

func TestChangeMemberRole_LastAdminGuard(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()
	orgID, tenantID := e.orgAndTenant(t)
	only := e.add(t, orgID, tenantID, "only@example.com", tenancy.RoleAdmin)
	other := e.add(t, orgID, tenantID, "other@example.com", tenancy.RolePublisher)

	if _, err := e.tenancy.ChangeMemberRole(ctx, tenantID, only.ID, tenancy.RolePublisher); !errors.Is(err, tenancy.ErrLastAdmin) {
		t.Fatalf("demote only admin: %v, want ErrLastAdmin", err)
	}
	if _, err := e.tenancy.RemoveMember(ctx, tenantID, only.ID); !errors.Is(err, tenancy.ErrLastAdmin) {
		t.Fatalf("remove only admin: %v, want ErrLastAdmin", err)
	}
	// Staying admin is fine, as is demoting a non-admin or promoting.
	if rc, err := e.tenancy.ChangeMemberRole(ctx, tenantID, only.ID, tenancy.RoleAdmin); err != nil || rc.Changed {
		t.Fatalf("admin -> admin: %+v %v", rc, err)
	}
	if rc, err := e.tenancy.ChangeMemberRole(ctx, tenantID, other.ID, tenancy.RoleAdmin); err != nil || !rc.Changed || rc.PreviousRole != tenancy.RolePublisher {
		t.Fatalf("promote: %+v %v", rc, err)
	}
	// With two admins, one may go.
	if _, err := e.tenancy.ChangeMemberRole(ctx, tenantID, only.ID, tenancy.RoleReader); err != nil {
		t.Fatalf("demote with another admin: %v", err)
	}
	if _, err := e.tenancy.ChangeMemberRole(ctx, tenantID, other.ID, tenancy.RoleReader); !errors.Is(err, tenancy.ErrLastAdmin) {
		t.Fatalf("demote the remaining admin: %v, want ErrLastAdmin", err)
	}
	// Unknown and non-member ids are not found, not 500s.
	if _, err := e.tenancy.ChangeMemberRole(ctx, tenantID, "not-a-uuid", tenancy.RolePublisher); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("bad id: %v, want ErrNotFound", err)
	}
	if _, err := e.tenancy.RemoveMember(ctx, tenantID, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("unknown id: %v, want ErrNotFound", err)
	}
}

// Two admins demoting each other at once must not both succeed.
func TestChangeMemberRole_LastAdminGuardIsRaceSafe(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()

	for round := range 15 {
		orgID, tenantID := e.orgAndTenant(t)
		a := e.add(t, orgID, tenantID, "a@example.com", tenancy.RoleAdmin)
		b := e.add(t, orgID, tenantID, "b@example.com", tenancy.RoleAdmin)

		var wg sync.WaitGroup
		errs := make([]error, 2)
		start := make(chan struct{})
		for i, id := range []string{a.ID, b.ID} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				if round%2 == 0 {
					_, errs[i] = e.tenancy.ChangeMemberRole(ctx, tenantID, id, tenancy.RoleReader)
				} else {
					_, errs[i] = e.tenancy.RemoveMember(ctx, tenantID, id)
				}
			}()
		}
		close(start)
		wg.Wait()

		ok := 0
		for _, err := range errs {
			switch {
			case err == nil:
				ok++
			case errors.Is(err, tenancy.ErrLastAdmin):
			default:
				t.Fatalf("round %d: unexpected error %v", round, err)
			}
		}
		if ok != 1 {
			t.Fatalf("round %d: %d of 2 concurrent demotions succeeded (%v), want exactly 1", round, ok, errs)
		}
		var admins int
		if err := e.db.NewRaw(`SELECT count(*) FROM memberships m JOIN roles r ON r.id = m.role_id
WHERE m.tenant_id = ? AND r.name = 'admin' AND r.tenant_id IS NULL`, tenantID).Scan(ctx, &admins); err != nil {
			t.Fatal(err)
		}
		if admins != 1 {
			t.Fatalf("round %d: %d admins left, want 1", round, admins)
		}
	}
}

func TestChangeMemberRole_RevokesTokensBeyondTheNewRole(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()
	orgID, tenantID := e.orgAndTenant(t)
	e.add(t, orgID, tenantID, "root@example.com", tenancy.RoleAdmin)
	u := e.add(t, orgID, tenantID, "dev@example.com", tenancy.RoleAdmin)
	other := e.add(t, orgID, tenantID, "other@example.com", tenancy.RoleAdmin)

	adminTok := e.token(t, tenantID, "admin tok", tenancy.RoleAdmin, u.ID)
	publisherTok := e.token(t, tenantID, "publisher tok", tenancy.RolePublisher, u.ID)
	roTok := e.token(t, tenantID, "ro tok", tenancy.RoleReader, u.ID)
	otherTok := e.token(t, tenantID, "other's", tenancy.RoleAdmin, other.ID)

	rc, err := e.tenancy.ChangeMemberRole(ctx, tenantID, u.ID, tenancy.RolePublisher)
	if err != nil {
		t.Fatal(err)
	}
	// The admin token exceeds publisher; the publisher token matches; the
	// reader token is a subset of publisher's permissions.
	if !rc.Changed || rc.TokensRevoked != 1 {
		t.Fatalf("RoleChange = %+v, want 1 token revoked", rc)
	}
	live := map[string]bool{}
	page, err := e.tokens.ListTokens(ctx, tenantID, auth.TokenListFilter{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	for _, tok := range page.Records {
		live[tok.ID] = true
	}
	if live[adminTok] || !live[publisherTok] || !live[roTok] || !live[otherTok] {
		t.Fatalf("live tokens = %v, want only the admin token of the demoted user gone", live)
	}

	// Promoting revokes nothing.
	rc, err = e.tenancy.ChangeMemberRole(ctx, tenantID, u.ID, tenancy.RoleAdmin)
	if err != nil || rc.TokensRevoked != 0 {
		t.Fatalf("promote: %+v %v", rc, err)
	}
}

func TestRemoveMember_RevokesOnlyThisTenantsAccess(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()
	orgID, t1 := e.orgAndTenant(t)
	t2 := e.tenantIn(t, orgID)
	e.add(t, orgID, t1, "root@example.com", tenancy.RoleAdmin)
	u := e.add(t, orgID, t1, "both@example.com", tenancy.RolePublisher)
	if _, err := e.tenancy.AddMember(ctx, tenancy.AddMemberParams{OrganizationID: orgID, TenantID: t2, Email: "both@example.com", Role: tenancy.RolePublisher}); err != nil {
		t.Fatal(err)
	}

	s1a := e.session(t, u.ID, t1)
	e.session(t, u.ID, t1)
	s2 := e.session(t, u.ID, t2)
	tok1 := e.token(t, t1, "t1 tok", tenancy.RolePublisher, u.ID)
	e.token(t, t1, "t1 tok 2", tenancy.RoleReader, u.ID)
	tok2 := e.token(t, t2, "t2 tok", tenancy.RolePublisher, u.ID)

	res, err := e.tenancy.RemoveMember(ctx, t1, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res.SessionsRevoked != 2 || res.TokensRevoked != 2 || res.UserDeleted {
		t.Fatalf("removal = %+v, want 2 sessions and 2 tokens revoked, user kept (still in tenant 2)", res)
	}

	sessions, err := e.sessions.ListSessionsForUser(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].ID != s2 || sessions[0].TenantID != t2 {
		t.Fatalf("sessions left = %+v, want only tenant 2's %s (not %s)", sessions, s2, s1a)
	}
	var live1, live2 int
	if err := e.db.NewRaw("SELECT count(*) FROM api_tokens WHERE tenant_id = ? AND created_by = ? AND revoked_at IS NULL", t1, u.ID).Scan(ctx, &live1); err != nil {
		t.Fatal(err)
	}
	if err := e.db.NewRaw("SELECT count(*) FROM api_tokens WHERE id = ? AND revoked_at IS NULL", tok2).Scan(ctx, &live2); err != nil {
		t.Fatal(err)
	}
	if live1 != 0 || live2 != 1 {
		t.Fatalf("tokens live: tenant 1 = %d (want 0, %s revoked), tenant 2's = %d (want 1)", live1, tok1, live2)
	}
	if _, err := e.tenancy.GetUser(ctx, u.ID); err != nil {
		t.Fatalf("user row should survive: %v", err)
	}

	res, err = e.tenancy.RemoveMember(ctx, t2, u.ID)
	if err != nil || !res.UserDeleted || res.SessionsRevoked != 1 || res.TokensRevoked != 1 {
		t.Fatalf("last removal = %+v %v", res, err)
	}
	if _, err := e.tenancy.GetUser(ctx, u.ID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("user row should be gone: %v", err)
	}
	if _, err := e.tenancy.RemoveMember(ctx, t2, u.ID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("second removal: %v, want ErrNotFound", err)
	}
}

// A member needs an email: with none, every such person of the organization
// would resolve to the first one's user row.
func TestAddMember_RefusesAnEmptyEmail(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()
	orgID, t1 := e.orgAndTenant(t)

	for _, email := range []string{"", "  "} {
		_, err := e.tenancy.AddMember(ctx, tenancy.AddMemberParams{OrganizationID: orgID, TenantID: t1, Email: email, Role: tenancy.RoleReader})
		if !errors.Is(err, tenancy.ErrEmailRequired) {
			t.Fatalf("AddMember(%q): %v, want ErrEmailRequired", email, err)
		}
		if _, err := e.tenancy.CreateUser(ctx, orgID, email); !errors.Is(err, tenancy.ErrEmailRequired) {
			t.Fatalf("CreateUser(%q): %v, want ErrEmailRequired", email, err)
		}
		if _, err := tenancy.AddMemberWithinLimit(ctx, e.tenancy, nil, tenancy.AddMemberParams{OrganizationID: orgID, TenantID: t1, Email: email, Role: tenancy.RoleReader}); !errors.Is(err, tenancy.ErrEmailRequired) {
			t.Fatalf("AddMemberWithinLimit(%q): %v, want ErrEmailRequired", email, err)
		}
	}
	if _, err := e.tenancy.GetUserByEmail(ctx, orgID, ""); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("a user with an empty email exists: %v", err)
	}
}

func TestAddMember_DuplicatesAndSeatLimit(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()
	orgID, t1 := e.orgAndTenant(t)
	t2 := e.tenantIn(t, orgID)
	add := func(tenantID, email string, max int) error {
		_, err := e.tenancy.AddMember(ctx, tenancy.AddMemberParams{OrganizationID: orgID, TenantID: tenantID, Email: email, Role: tenancy.RoleReader, MaxMembers: max})
		return err
	}

	if err := add(t1, "a@example.com", 3); err != nil {
		t.Fatal(err)
	}
	if err := add(t1, "A@Example.com", 3); !errors.Is(err, tenancy.ErrMemberExists) {
		t.Fatalf("duplicate (case-insensitive): %v, want ErrMemberExists", err)
	}
	if err := add(t1, "b@example.com", 3); err != nil {
		t.Fatal(err)
	}
	// An invite reserves a seat.
	if _, err := e.tenancy.CreateInviteWithinLimit(ctx, orgID, t1, "octo", tenancy.RoleReader, "", 3); err != nil {
		t.Fatal(err)
	}
	var lim *tenancy.SeatLimitError
	if err := add(t1, "c@example.com", 3); !errors.As(err, &lim) || lim.Limit != 3 || lim.Used != 3 {
		t.Fatalf("over limit: %v, want SeatLimitError 3 of 3", err)
	}
	if _, err := e.tenancy.CreateInviteWithinLimit(ctx, orgID, t2, "cat", tenancy.RoleReader, "", 3); !errors.As(err, &lim) {
		t.Fatalf("invite over limit: %v, want SeatLimitError", err)
	}
	// Someone already in the organization takes no new seat in another tenant.
	if err := add(t2, "a@example.com", 3); err != nil {
		t.Fatalf("existing org member into a second tenant: %v", err)
	}
	// Unlimited when the limit is unset.
	if err := add(t1, "c@example.com", 0); err != nil {
		t.Fatalf("no limit: %v", err)
	}
	members, invites, err := e.tenancy.CountSeats(ctx, orgID)
	if err != nil || members != 3 || invites != 1 {
		t.Fatalf("CountSeats = %d, %d, %v; want 3 members, 1 invite", members, invites, err)
	}
	// An expired invite no longer holds a seat.
	e.exec(t, "UPDATE pending_invites SET expires_at = now() - interval '1 minute' WHERE tenant_id = ?", t1)
	if _, invites, _ := e.tenancy.CountSeats(ctx, orgID); invites != 0 {
		t.Fatalf("expired invites counted: %d", invites)
	}
}

func TestSeatLimit_ConcurrentAddsStopAtTheLimit(t *testing.T) {
	e := newMembersEnv(t)
	orgID, tenantID := e.orgAndTenant(t)

	var wg sync.WaitGroup
	var mu sync.Mutex
	succeeded := 0
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := e.tenancy.AddMember(context.Background(), tenancy.AddMemberParams{
				OrganizationID: orgID, TenantID: tenantID, Email: fmt.Sprintf("p%d@example.com", i), Role: tenancy.RoleReader, MaxMembers: 3,
			})
			if err == nil {
				mu.Lock()
				succeeded++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if succeeded != 3 {
		t.Fatalf("%d concurrent adds succeeded, want exactly the limit (3)", succeeded)
	}
}

// The enterprise sso_identities table is picked up when it exists.
func TestListMembers_SSOIdentitiesWhenTheTableExists(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()
	orgID, tenantID := e.orgAndTenant(t)
	u := e.add(t, orgID, tenantID, "sso@example.com", tenancy.RolePublisher)
	// A temporary table, on the one connection this test uses: it shadows the
	// enterprise table of the same name for this session only. The database is
	// shared with the enterprise stack and suites, whose real sso_identities
	// must never be created over, filled or dropped here, and a temporary
	// table disappears with the connection.
	e.db.DB.SetMaxOpenConns(1)
	e.exec(t, `CREATE TEMP TABLE sso_identities (
connection_id uuid NOT NULL DEFAULT gen_random_uuid(), external_subject text NOT NULL,
tenancy_user_id uuid NOT NULL,
external_login text NOT NULL DEFAULT '', name text NOT NULL DEFAULT '', avatar_url text NOT NULL DEFAULT '')`)
	e.exec(t, "INSERT INTO sso_identities (external_subject, tenancy_user_id, name) VALUES ('sub', ?, 'Sso Person')", u.ID)

	fresh := tenancypg.New(e.db, rbacpg.New(e.db))
	page, err := fresh.ListMembers(ctx, tenantID, tenancy.MemberListFilter{})
	if err != nil || len(page.Records) != 1 {
		t.Fatalf("ListMembers: %+v %v", page, err)
	}
	m := page.Records[0]
	if !slices.Equal(m.AuthProviders, []string{"sso"}) || m.DisplayName != "Sso Person" || m.Status != tenancy.MemberStatusActive {
		t.Fatalf("member = %+v", m)
	}
}

func TestListInvites_InviterEmailAndExpired(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()
	orgID, tenantID := e.orgAndTenant(t)
	admin := e.add(t, orgID, tenantID, "boss@example.com", tenancy.RoleAdmin)

	if _, err := e.tenancy.CreateInvite(ctx, tenantID, "live-one", tenancy.RolePublisher, admin.ID); err != nil {
		t.Fatal(err)
	}
	old, err := e.tenancy.CreateInvite(ctx, tenantID, "old-one", tenancy.RolePublisher, "")
	if err != nil {
		t.Fatal(err)
	}
	e.exec(t, "UPDATE pending_invites SET expires_at = now() - interval '1 minute' WHERE id = ?", old.ID)

	invites, err := e.tenancy.ListInvites(ctx, tenantID)
	if err != nil || len(invites) != 2 {
		t.Fatalf("ListInvites = %+v, %v", invites, err)
	}
	for _, inv := range invites {
		switch inv.GitHubLogin {
		case "live-one":
			if inv.InvitedByEmail != "boss@example.com" || inv.Expired {
				t.Errorf("live invite = %+v", inv)
			}
		case "old-one":
			if inv.InvitedByEmail != "" || !inv.Expired {
				t.Errorf("expired invite = %+v", inv)
			}
		}
	}
}

// NewUserOnly never joins a user who is already there, whatever the email's
// case, and CreateUser names the same conflict.
func TestAddMember_NewUserOnly(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()
	orgID, t1 := e.orgAndTenant(t)
	t2 := e.tenantIn(t, orgID)
	p := tenancy.AddMemberParams{OrganizationID: orgID, TenantID: t1, Email: "new@example.com", Role: tenancy.RoleReader, NewUserOnly: true}
	user, err := e.tenancy.AddMember(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	p.TenantID, p.Email = t2, "NEW@example.com"
	if _, err := e.tenancy.AddMember(ctx, p); !errors.Is(err, tenancy.ErrUserExists) {
		t.Fatalf("existing user: %v, want ErrUserExists", err)
	}
	if _, err := e.tenancy.GetMembership(ctx, user.ID, t2); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("the refused add made a membership: %v", err)
	}
	if _, err := e.tenancy.CreateUser(ctx, orgID, "new@example.com"); !errors.Is(err, tenancy.ErrUserExists) {
		t.Fatalf("CreateUser twice: %v, want ErrUserExists", err)
	}
}
