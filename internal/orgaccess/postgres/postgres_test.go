package postgres_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	"github.com/kurra-dev/kurra/internal/orgaccess"
	orgaccesspg "github.com/kurra-dev/kurra/internal/orgaccess/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

type env struct {
	db      *bun.DB
	store   *orgaccesspg.Store
	org     *orgpg.Store
	tenancy *tenancypg.Store
}

func newEnv(t *testing.T) *env {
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
	return &env{
		db:      database,
		store:   orgaccesspg.New(database),
		org:     orgpg.New(database),
		tenancy: tenancypg.New(database, rbacpg.New(database)),
	}
}

func uniqueSlug(prefix string) string {
	return prefix + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}

// orgWithUsers creates an organization with one tenant and n users.
func (e *env) orgWithUsers(t *testing.T, n int) (orgID, tenantID string, users []string) {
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
	for i := range n {
		u, err := e.tenancy.CreateUser(ctx, o.ID, "user"+strconv.Itoa(i)+"@example.com")
		if err != nil {
			t.Fatalf("CreateUser: %v", err)
		}
		users = append(users, u.ID)
	}
	return o.ID, tn.ID, users
}

func TestStore_GrantListRemove(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	orgID, _, users := e.orgWithUsers(t, 2)

	if _, err := e.store.GetMembership(ctx, users[0], orgID); !errors.Is(err, orgaccess.ErrNotFound) {
		t.Fatalf("GetMembership before grant: %v, want ErrNotFound", err)
	}
	if _, err := e.store.GetMembership(ctx, "not-a-uuid", orgID); !errors.Is(err, orgaccess.ErrNotFound) {
		t.Fatalf("GetMembership of a malformed id: %v, want ErrNotFound", err)
	}
	m, prev, err := e.store.GrantOrgRole(ctx, users[0], orgID, tenancy.OrgRoleOwner)
	if err != nil || m.Role != tenancy.OrgRoleOwner || prev != "" {
		t.Fatalf("GrantOrgRole owner: %+v prev=%q err=%v", m, prev, err)
	}
	if _, _, err := e.store.GrantOrgRole(ctx, users[1], orgID, tenancy.OrgRoleViewer); err != nil {
		t.Fatalf("GrantOrgRole viewer: %v", err)
	}
	if _, prev, err = e.store.GrantOrgRole(ctx, users[1], orgID, tenancy.OrgRoleAuditor); err != nil || prev != tenancy.OrgRoleViewer {
		t.Fatalf("GrantOrgRole change: prev=%q err=%v", prev, err)
	}
	if _, _, err := e.store.GrantOrgRole(ctx, users[1], orgID, "superuser"); !errors.Is(err, orgaccess.ErrInvalidRole) {
		t.Fatalf("GrantOrgRole invalid role: %v", err)
	}
	list, err := e.store.ListMemberships(ctx, orgID)
	if err != nil || len(list) != 2 {
		t.Fatalf("ListMemberships: %+v err=%v", list, err)
	}
	removed, err := e.store.RemoveMembership(ctx, users[1], orgID)
	if err != nil || removed != tenancy.OrgRoleAuditor {
		t.Fatalf("RemoveMembership: removed=%q err=%v", removed, err)
	}
	if _, err := e.store.RemoveMembership(ctx, users[1], orgID); !errors.Is(err, orgaccess.ErrNotFound) {
		t.Fatalf("RemoveMembership twice: %v, want ErrNotFound", err)
	}
}

func TestStore_LastOwnerProtection(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	orgID, _, users := e.orgWithUsers(t, 2)
	if _, _, err := e.store.GrantOrgRole(ctx, users[0], orgID, tenancy.OrgRoleOwner); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.store.GrantOrgRole(ctx, users[0], orgID, tenancy.OrgRoleViewer); !errors.Is(err, orgaccess.ErrLastOwner) {
		t.Fatalf("demoting the last owner: %v, want ErrLastOwner", err)
	}
	if _, err := e.store.RemoveMembership(ctx, users[0], orgID); !errors.Is(err, orgaccess.ErrLastOwner) {
		t.Fatalf("removing the last owner: %v, want ErrLastOwner", err)
	}
	if _, _, err := e.store.GrantOrgRole(ctx, users[1], orgID, tenancy.OrgRoleOwner); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.store.GrantOrgRole(ctx, users[0], orgID, tenancy.OrgRoleViewer); err != nil {
		t.Fatalf("demoting one of two owners: %v", err)
	}
	if m, _ := e.store.GetMembership(ctx, users[1], orgID); m.Role != tenancy.OrgRoleOwner {
		t.Fatalf("remaining owner: %+v", m)
	}
}

// Two owners demote and remove each other at the same time: exactly one
// change may win, or the organization would be left without an owner.
func TestStore_ConcurrentDemotionLeavesAnOwner(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for round := range 10 {
		orgID, _, users := e.orgWithUsers(t, 2)
		for _, u := range users {
			if _, _, err := e.store.GrantOrgRole(ctx, u, orgID, tenancy.OrgRoleOwner); err != nil {
				t.Fatal(err)
			}
		}
		var wg sync.WaitGroup
		errs := make([]error, 2)
		start := make(chan struct{})
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, _, errs[0] = e.store.GrantOrgRole(ctx, users[0], orgID, tenancy.OrgRoleViewer)
		}()
		go func() {
			defer wg.Done()
			<-start
			_, errs[1] = e.store.RemoveMembership(ctx, users[1], orgID)
		}()
		close(start)
		wg.Wait()

		succeeded := 0
		for _, err := range errs {
			switch {
			case err == nil:
				succeeded++
			case !errors.Is(err, orgaccess.ErrLastOwner):
				t.Fatalf("round %d: unexpected error %v", round, err)
			}
		}
		if succeeded != 1 {
			t.Fatalf("round %d: %d of 2 concurrent changes succeeded (%v), want exactly 1", round, succeeded, errs)
		}
		owners, err := orgaccesspg.CountOwners(ctx, e.db, orgID)
		if err != nil || owners != 1 {
			t.Fatalf("round %d: owners=%d err=%v, want 1", round, owners, err)
		}
	}
}

func TestStore_GrantFirstOwnerOnlyOnce(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	orgID, _, users := e.orgWithUsers(t, 3)

	var wg sync.WaitGroup
	errs := make([]error, 2)
	start := make(chan struct{})
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, errs[i] = e.store.GrantFirstOwner(ctx, users[i], orgID)
		}()
	}
	close(start)
	wg.Wait()
	won := 0
	for _, err := range errs {
		switch {
		case err == nil:
			won++
		case !errors.Is(err, orgaccess.ErrOwnerExists):
			t.Fatalf("unexpected error %v", err)
		}
	}
	if won != 1 {
		t.Fatalf("%d concurrent first-owner grants won (%v), want exactly 1", won, errs)
	}
	if _, err := e.store.GrantFirstOwner(ctx, users[2], orgID); !errors.Is(err, orgaccess.ErrOwnerExists) {
		t.Fatalf("GrantFirstOwner with an owner present: %v, want ErrOwnerExists", err)
	}
}

// The migration's backfill makes every system admin of a tenant an owner
// of an organization that has none, and leaves an organization that has
// one alone. Its statements are idempotent, so the test re-runs them.
func TestMigration_BackfillsOwners(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()

	ownerless, tenantA, usersA := e.orgWithUsers(t, 3)
	if _, err := e.tenancy.AddMembership(ctx, usersA[0], tenantA, tenancy.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	if _, err := e.tenancy.AddMembership(ctx, usersA[1], tenantA, tenancy.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	if _, err := e.tenancy.AddMembership(ctx, usersA[2], tenantA, tenancy.RoleReader); err != nil {
		t.Fatal(err)
	}

	owned, tenantB, usersB := e.orgWithUsers(t, 2)
	if _, err := e.tenancy.AddMembership(ctx, usersB[0], tenantB, tenancy.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	if _, err := e.tenancy.AddMembership(ctx, usersB[1], tenantB, tenancy.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.store.GrantOrgRole(ctx, usersB[0], owned, tenancy.OrgRoleOwner); err != nil {
		t.Fatal(err)
	}

	up, err := os.ReadFile(filepath.Join("..", "..", "db", "migrations", "20261006100000_org_memberships.tx.up.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.ExecContext(ctx, string(up)); err != nil {
		t.Fatalf("re-run up migration: %v", err)
	}

	for i, want := range []bool{true, true, false} {
		m, err := e.store.GetMembership(ctx, usersA[i], ownerless)
		if got := err == nil && m.Role == tenancy.OrgRoleOwner; got != want {
			t.Errorf("ownerless org, user %d: owner=%v (err %v), want %v", i, got, err, want)
		}
	}
	if _, err := e.store.GetMembership(ctx, usersB[1], owned); !errors.Is(err, orgaccess.ErrNotFound) {
		t.Errorf("an organization with an owner must not be backfilled: %v", err)
	}
}
