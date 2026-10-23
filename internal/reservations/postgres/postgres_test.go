package postgres_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/reservations"
	reservationspg "github.com/kurra-dev/kurra/internal/reservations/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

type env struct {
	db   *bun.DB
	regs *registriespg.Store
	rs   *reservationspg.Store
	org  *orgpg.Store
	ten  *tenancypg.Store
}

func setup(t *testing.T) env {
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
	return env{
		db:   database,
		regs: registriespg.New(database, registries.BaseDomain("registry.example.com")),
		rs:   reservationspg.New(database),
		org:  orgpg.New(database),
		ten:  tenancypg.New(database, rbacpg.New(database)),
	}
}

func uniq(prefix string) string {
	return prefix + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}

func (e env) organization(t *testing.T) string {
	t.Helper()
	o, err := e.org.CreateOrganization(context.Background(), "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	return o.ID
}

func (e env) tenant(t *testing.T, orgID string) string {
	t.Helper()
	tn, err := e.ten.CreateTenant(context.Background(), orgID, "Team", uniq("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	return tn.ID
}

func (e env) hosted(t *testing.T, tenantID string, eco ecosystem.Ecosystem) registries.Registry {
	t.Helper()
	r, err := e.regs.Create(context.Background(), registries.Registry{
		TenantID: tenantID, Ecosystem: eco, Kind: registries.KindHosted,
		Slug: uniq("h"), DisplayName: "Hosted",
	})
	if err != nil {
		t.Fatalf("create hosted registry: %v", err)
	}
	return r
}

func TestAddListRemove(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t, e.organization(t))
	reg := e.hosted(t, tenantID, registries.NPM)

	r, err := e.rs.Add(ctx, tenantID, reg.ID, "@Acme", "user-1")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if r.ID == "" || r.RegistryID != reg.ID || r.TenantID != tenantID || r.OrganizationID == "" ||
		r.Ecosystem != registries.NPM || r.Pattern != "@Acme" || r.NormalizedPattern != "@acme" ||
		r.CreatedBy != "user-1" || r.CreatedAt.IsZero() {
		t.Fatalf("Add: unexpected row %+v", r)
	}

	got, err := e.rs.List(ctx, tenantID, reg.ID)
	if err != nil || len(got) != 1 || got[0].ID != r.ID {
		t.Fatalf("List: %+v, %v", got, err)
	}

	if _, err := e.rs.Remove(ctx, tenantID, reg.ID, r.ID); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := e.rs.Remove(ctx, tenantID, reg.ID, r.ID); !errors.Is(err, reservations.ErrNotFound) {
		t.Fatalf("second Remove: got %v, want ErrNotFound", err)
	}
	if got, _ := e.rs.List(ctx, tenantID, reg.ID); len(got) != 0 {
		t.Fatalf("List after Remove: %+v", got)
	}
	// The name can be reserved again once released.
	if _, err := e.rs.Add(ctx, tenantID, reg.ID, "@acme", "user-1"); err != nil {
		t.Fatalf("re-Add: %v", err)
	}
}

func TestAddValidation(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t, e.organization(t))
	reg := e.hosted(t, tenantID, registries.Maven)

	if _, err := e.rs.Add(ctx, tenantID, reg.ID, "com..acme", ""); !errors.Is(err, reservations.ErrInvalidPattern) {
		t.Fatalf("invalid pattern: got %v", err)
	}
	if _, err := e.rs.Add(ctx, tenantID, "not-a-uuid", "com.acme", ""); !errors.Is(err, reservations.ErrNotFound) {
		t.Fatalf("bad registry id: got %v", err)
	}
	mirror, err := e.regs.Create(ctx, registries.Registry{
		TenantID: tenantID, Ecosystem: registries.Maven, Kind: registries.KindMirror,
		Slug: uniq("m"), DisplayName: "m", UpstreamURL: "https://upstream.example.com",
	})
	if err != nil {
		t.Fatalf("create mirror: %v", err)
	}
	if _, err := e.rs.Add(ctx, tenantID, mirror.ID, "com.acme", ""); !errors.Is(err, reservations.ErrNotHosted) {
		t.Fatalf("mirror: got %v, want ErrNotHosted", err)
	}
	if _, err := e.regs.Remove(ctx, tenantID, reg.ID); err != nil {
		t.Fatalf("Remove registry: %v", err)
	}
	if _, err := e.rs.Add(ctx, tenantID, reg.ID, "com.acme", ""); !errors.Is(err, reservations.ErrRegistryInactive) {
		t.Fatalf("removed registry: got %v, want ErrRegistryInactive", err)
	}
}

func TestOverlapAcrossOrganisation(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	orgID := e.organization(t)
	t1, t2 := e.tenant(t, orgID), e.tenant(t, orgID)
	r1, r2 := e.hosted(t, t1, registries.Maven), e.hosted(t, t2, registries.Maven)

	first, err := e.rs.Add(ctx, t1, r1.ID, "com.acme", "")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	// Another registry of the same tenant, and another tenant of the same
	// organisation, both conflict, in either direction.
	other := e.hosted(t, t1, registries.Maven)
	for _, tc := range []struct{ tenant, reg, pattern string }{
		{t1, other.ID, "com.acme.billing"},
		{t2, r2.ID, "com.acme"},
		{t2, r2.ID, "COM.ACME.billing"},
		{t1, r1.ID, "com.acme"}, // its own registry's duplicate
	} {
		_, err := e.rs.Add(ctx, tc.tenant, tc.reg, tc.pattern, "")
		var ce *reservations.ConflictError
		if !errors.Is(err, reservations.ErrOverlap) || !errors.As(err, &ce) || ce.With.ID != first.ID ||
			ce.With.RegistryID != r1.ID {
			t.Fatalf("Add %q: got %v (%+v), want conflict with the first reservation", tc.pattern, err, ce)
		}
	}
	// A longer reservation first makes the shorter prefix conflict.
	if _, err := e.rs.Add(ctx, t2, r2.ID, "org.beta.billing", ""); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if _, err := e.rs.Add(ctx, t1, r1.ID, "org.beta", ""); !errors.Is(err, reservations.ErrOverlap) {
		t.Fatalf("prefix over existing: got %v, want ErrOverlap", err)
	}
	// Dot-segment, not string, prefix: a sibling is fine.
	if _, err := e.rs.Add(ctx, t2, r2.ID, "com.acmecorp", ""); err != nil {
		t.Fatalf("sibling groupId: %v", err)
	}
	// Another ecosystem does not interfere.
	npm := e.hosted(t, t1, registries.NPM)
	if _, err := e.rs.Add(ctx, t1, npm.ID, "@acme", ""); err != nil {
		t.Fatalf("other ecosystem: %v", err)
	}
}

func TestOrganisationsAreIndependent(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	t1, t2 := e.tenant(t, e.organization(t)), e.tenant(t, e.organization(t))
	r1, r2 := e.hosted(t, t1, registries.NPM), e.hosted(t, t2, registries.NPM)

	if _, err := e.rs.Add(ctx, t1, r1.ID, "@acme", ""); err != nil {
		t.Fatalf("org 1: %v", err)
	}
	if _, err := e.rs.Add(ctx, t2, r2.ID, "@acme", ""); err != nil {
		t.Fatalf("org 2 may reserve the same name: %v", err)
	}
	// Tenant scoping: another tenant's registry and reservation are absent.
	if _, err := e.rs.List(ctx, t2, r1.ID); !errors.Is(err, reservations.ErrNotFound) {
		t.Fatalf("List across tenants: got %v", err)
	}
	if _, err := e.rs.Add(ctx, t2, r1.ID, "@other", ""); !errors.Is(err, reservations.ErrNotFound) {
		t.Fatalf("Add across tenants: got %v", err)
	}
	mine, _ := e.rs.List(ctx, t1, r1.ID)
	if _, err := e.rs.Remove(ctx, t2, r1.ID, mine[0].ID); !errors.Is(err, reservations.ErrNotFound) {
		t.Fatalf("Remove across tenants: got %v", err)
	}
	if _, err := e.rs.Remove(ctx, t1, r2.ID, mine[0].ID); !errors.Is(err, reservations.ErrNotFound) {
		t.Fatalf("Remove under the wrong registry: got %v", err)
	}
}

func TestListForOrgOf(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	orgID := e.organization(t)
	t1, t2 := e.tenant(t, orgID), e.tenant(t, orgID)
	outsider := e.tenant(t, e.organization(t))
	mustAdd := func(tenant string, eco ecosystem.Ecosystem, pattern string) {
		t.Helper()
		reg := e.hosted(t, tenant, eco)
		if _, err := e.rs.Add(ctx, tenant, reg.ID, pattern, ""); err != nil {
			t.Fatalf("Add %s: %v", pattern, err)
		}
	}
	mustAdd(t1, registries.NPM, "@one")
	mustAdd(t2, registries.NPM, "@two")
	mustAdd(t1, registries.PyPI, "three")
	mustAdd(outsider, registries.NPM, "@outside")

	got, err := e.rs.ListForOrgOf(ctx, t1, registries.NPM)
	if err != nil || len(got) != 2 {
		t.Fatalf("ListForOrgOf: %+v, %v", got, err)
	}
	for _, r := range got {
		if r.NormalizedPattern == "@outside" || r.Ecosystem != registries.NPM {
			t.Fatalf("ListForOrgOf leaked %+v", r)
		}
	}
}

// Two concurrent overlapping reservations: exactly one wins.
func TestConcurrentOverlappingAddsOneWins(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	orgID := e.organization(t)

	const n = 12
	type target struct{ tenant, reg string }
	targets := make([]target, n)
	for i := range targets {
		tenant := e.tenant(t, orgID)
		targets[i] = target{tenant, e.hosted(t, tenant, registries.NuGet).ID}
	}
	// Every pair overlaps: they are all on one chain of prefixes.
	patterns := []string{"Contoso", "Contoso.Core", "contoso.core.utils", "CONTOSO.Core", "Contoso", "contoso.core",
		"Contoso.Core.Utils", "Contoso.Core", "contoso", "Contoso.*", "contoso.CORE.utils", "Contoso.Core.Utils"}

	var wg sync.WaitGroup
	errs := make([]error, n)
	start := make(chan struct{})
	for i := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, errs[i] = e.rs.Add(ctx, targets[i].tenant, targets[i].reg, patterns[i], "")
		}()
	}
	close(start)
	wg.Wait()

	wins := 0
	for i, err := range errs {
		switch {
		case err == nil:
			wins++
		case !errors.Is(err, reservations.ErrOverlap):
			t.Errorf("add %d (%q): unexpected error %v", i, patterns[i], err)
		}
	}
	if wins != 1 {
		t.Fatalf("%d concurrent overlapping reservations succeeded, want exactly 1", wins)
	}
	all, err := e.rs.ListForOrgOf(ctx, targets[0].tenant, registries.NuGet)
	if err != nil || len(all) != 1 {
		t.Fatalf("stored reservations: %+v, %v", all, err)
	}
}

// The race window is narrow, so the test above can pass by luck; this one
// holds the organisation's lock and shows Add waits for it.
func TestAddWaitsForOrganisationLock(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	orgID := e.organization(t)
	tenantID := e.tenant(t, orgID)
	reg := e.hosted(t, tenantID, registries.NPM)
	other := e.hosted(t, tenantID, registries.NPM)

	// Another ecosystem's lock does not hold it up.
	pypiHeld, err := e.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer pypiHeld.Rollback()
	if _, err := pypiHeld.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(?, 0))`,
		reservationspg.LockKey(orgID, registries.PyPI)); err != nil {
		t.Fatalf("lock: %v", err)
	}
	if _, err := e.rs.Add(ctx, tenantID, reg.ID, "@free", ""); err != nil {
		t.Fatalf("Add with an unrelated lock held: %v", err)
	}

	held, err := e.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer held.Rollback()
	if _, err := held.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(?, 0))`,
		reservationspg.LockKey(orgID, registries.NPM)); err != nil {
		t.Fatalf("lock: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := e.rs.Add(ctx, tenantID, other.ID, "@blocked", "")
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("Add finished while the organisation's lock was held: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := held.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Add after the lock was released: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("Add did not finish after the lock was released")
	}
}

// Non-overlapping concurrent adds all succeed (the lock serialises, it does
// not reject).
func TestConcurrentDisjointAddsAllWin(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t, e.organization(t))
	reg := e.hosted(t, tenantID, registries.Maven)

	const n = 8
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = e.rs.Add(ctx, tenantID, reg.ID, "com.group"+strconv.Itoa(i), "")
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("add %d: %v", i, err)
		}
	}
}

func TestStrictModeColumn(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t, e.organization(t))

	reg := e.hosted(t, tenantID, registries.NPM)
	if reg.StrictMode == nil || !*reg.StrictMode {
		t.Fatalf("hosted registry strict mode = %v, want default true", reg.StrictMode)
	}
	off := false
	updated, err := e.regs.Update(ctx, tenantID, reg.ID, registries.Update{StrictMode: &off})
	if err != nil || updated.StrictMode == nil || *updated.StrictMode {
		t.Fatalf("Update strict_mode=false: %+v, %v", updated.StrictMode, err)
	}
	explicitOff, err := e.regs.Create(ctx, registries.Registry{
		TenantID: tenantID, Ecosystem: registries.NPM, Kind: registries.KindHosted,
		Slug: uniq("h"), DisplayName: "x", StrictMode: &off,
	})
	if err != nil || explicitOff.StrictMode == nil || *explicitOff.StrictMode {
		t.Fatalf("Create strict off: %+v, %v", explicitOff.StrictMode, err)
	}

	mirror, err := e.regs.Create(ctx, registries.Registry{
		TenantID: tenantID, Ecosystem: registries.NPM, Kind: registries.KindMirror,
		Slug: uniq("m"), DisplayName: "m", UpstreamURL: "https://upstream.example.com",
	})
	if err != nil || mirror.StrictMode != nil {
		t.Fatalf("mirror strict mode = %v, %v; want nil", mirror.StrictMode, err)
	}
	on := true
	if _, err := e.regs.Update(ctx, tenantID, mirror.ID, registries.Update{StrictMode: &on}); !errors.Is(err, registries.ErrInvalid) {
		t.Fatalf("strict mode on a mirror: got %v, want ErrInvalid", err)
	}
}

// Reservations go with their registry (the row is only ever deleted when
// its tenant is), and a reservation cannot disagree with its registry.
func TestLockKey(t *testing.T) {
	if got, want := reservationspg.LockKey("org", ecosystem.NPM), "kurra:reservations:org:npm"; got != want {
		t.Errorf("LockKey = %q, want %q", got, want)
	}
}

func TestReservationIntegrity(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t, e.organization(t))
	reg := e.hosted(t, tenantID, registries.NPM)
	if _, err := e.rs.Add(ctx, tenantID, reg.ID, "@acme", ""); err != nil {
		t.Fatalf("Add: %v", err)
	}
	_, err := e.db.ExecContext(ctx, `UPDATE registry_reserved_names SET ecosystem = 'pypi' WHERE registry_id = ?`, reg.ID)
	if err == nil {
		t.Fatalf("a reservation's ecosystem was changed away from its registry's")
	}
	if _, err := e.db.ExecContext(ctx, `DELETE FROM registries WHERE id = ?`, reg.ID); err != nil {
		t.Fatalf("delete registry: %v", err)
	}
	var count int
	if err := e.db.NewRaw(`SELECT count(*) FROM registry_reserved_names WHERE registry_id = ?`, reg.ID).Scan(ctx, &count); err != nil || count != 0 {
		t.Fatalf("reservations after registry delete: %d, %v", count, err)
	}
}
