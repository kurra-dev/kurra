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
	"github.com/kurra-dev/kurra/internal/pagination"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	"github.com/kurra-dev/kurra/internal/tombstones"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

type env struct {
	db   *bun.DB
	regs *registriespg.Store
	org  *orgpg.Store
	ten  *tenancypg.Store
	ts   *tombstonespg.Store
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
		org:  orgpg.New(database),
		ten:  tenancypg.New(database, rbacpg.New(database)),
		ts:   tombstonespg.New(database),
	}
}

func uniq(prefix string) string {
	return prefix + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}

func (e env) tenant(t *testing.T) string {
	t.Helper()
	o, err := e.org.CreateOrganization(context.Background(), "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tn, err := e.ten.CreateTenant(context.Background(), o.ID, "Team", uniq("tenant"))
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

func TestAddAndIsTombstoned(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	reg := e.hosted(t, tenantID, registries.PyPI)

	got, created, err := e.ts.Add(ctx, tenantID, reg.ID, registries.PyPI, "Friendly_Bard", "1.0.0", tombstones.KindRemoved, "bad release", "user-1")
	if err != nil || !created {
		t.Fatalf("Add: %+v, created=%v, %v", got, created, err)
	}
	if got.ID == "" || got.TenantID != tenantID || got.RegistryID != reg.ID || got.Ecosystem != string(registries.PyPI) ||
		got.NameKey != "friendly-bard" || got.VersionKey != "1" || got.Kind != tombstones.KindRemoved ||
		got.Reason != "bad release" || got.CreatedBy != "user-1" || got.CreatedAt.IsZero() {
		t.Fatalf("Add returned %+v", got)
	}

	// Every spelling of the same release is tombstoned.
	for _, spelling := range []struct{ name, version string }{
		{"friendly-bard", "1.0"}, {"FRIENDLY.BARD", "1"}, {"friendly_bard", "v1.0.0.0"}, {"friendly-bard", "0!1.00"},
	} {
		ok, err := e.ts.IsTombstoned(ctx, tenantID, reg.ID, registries.PyPI, spelling.name, spelling.version)
		if err != nil || !ok {
			t.Errorf("IsTombstoned(%q, %q) = %v, %v", spelling.name, spelling.version, ok, err)
		}
	}
	for _, other := range []struct{ name, version string }{
		{"friendly-bard", "1.0.1"}, {"friendly-bard", "1.0.post1"}, {"other", "1.0"},
	} {
		if ok, _ := e.ts.IsTombstoned(ctx, tenantID, reg.ID, registries.PyPI, other.name, other.version); ok {
			t.Errorf("IsTombstoned(%q, %q) = true", other.name, other.version)
		}
	}
	// Another registry of the tenant does not share it.
	sibling := e.hosted(t, tenantID, registries.PyPI)
	if ok, _ := e.ts.IsTombstoned(ctx, tenantID, sibling.ID, registries.PyPI, "friendly-bard", "1.0"); ok {
		t.Fatalf("a tombstone leaked into another registry")
	}
	if _, err := e.ts.IsTombstoned(ctx, tenantID, reg.ID, registries.PyPI, "friendly-bard", "not a version"); !errors.Is(err, tombstones.ErrInvalidVersion) {
		t.Fatalf("invalid version: got %v", err)
	}

	// Idempotent: a second add in another spelling returns the first row.
	again, created, err := e.ts.Add(ctx, tenantID, reg.ID, registries.PyPI, "friendly-bard", "1.0", tombstones.KindRemoved, "later reason", "user-2")
	if err != nil || created || again.ID != got.ID || again.Reason != "bad release" || again.CreatedBy != "user-1" {
		t.Fatalf("second Add: %+v, created=%v, %v", again, created, err)
	}
}

func TestAddValidation(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	maven := e.hosted(t, tenantID, registries.Maven)
	docker := e.hosted(t, tenantID, registries.Docker)

	if _, _, err := e.ts.Add(ctx, tenantID, maven.ID, registries.Maven, "com.acme:lib", "1.0-SNAPSHOT", tombstones.KindRemoved, "", ""); !errors.Is(err, tombstones.ErrNotTombstonable) {
		t.Fatalf("snapshot: got %v", err)
	}
	if ok, err := e.ts.IsTombstoned(ctx, tenantID, maven.ID, registries.Maven, "com.acme:lib", "1.0-SNAPSHOT"); err != nil || ok {
		t.Fatalf("IsTombstoned(snapshot) = %v, %v", ok, err)
	}
	if _, _, err := e.ts.Add(ctx, tenantID, maven.ID, registries.Maven, "lib", "1.0", tombstones.KindRemoved, "", ""); !errors.Is(err, tombstones.ErrInvalidName) {
		t.Fatalf("bad Maven name: got %v", err)
	}
	if _, _, err := e.ts.Add(ctx, tenantID, maven.ID, registries.Maven, "com.acme:lib", "1.0", "gone", "", ""); !errors.Is(err, tombstones.ErrInvalidKind) {
		t.Fatalf("bad kind: got %v", err)
	}
	// Docker tombstones digests, not tags.
	if _, _, err := e.ts.Add(ctx, tenantID, docker.ID, registries.Docker, "team/app", "latest", tombstones.KindRemoved, "", ""); !errors.Is(err, tombstones.ErrInvalidVersion) {
		t.Fatalf("tag: got %v", err)
	}
	digest := "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if _, created, err := e.ts.Add(ctx, tenantID, docker.ID, registries.Docker, "Team/App", digest, tombstones.KindRemoved, "", ""); err != nil || !created {
		t.Fatalf("digest: created=%v, %v", created, err)
	}
	// The ecosystem must match the registry's.
	if _, _, err := e.ts.Add(ctx, tenantID, maven.ID, registries.NPM, "x", "1.0.0", tombstones.KindRemoved, "", ""); !errors.Is(err, tombstones.ErrNotFound) {
		t.Fatalf("wrong ecosystem: got %v", err)
	}
	if _, _, err := e.ts.Add(ctx, tenantID, "not-a-uuid", registries.Maven, "com.acme:lib", "1.0", tombstones.KindRemoved, "", ""); !errors.Is(err, tombstones.ErrNotFound) {
		t.Fatalf("bad registry id: got %v", err)
	}
}

func TestPurgedIsPermanent(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	reg := e.hosted(t, tenantID, registries.NPM)

	if _, _, err := e.ts.Add(ctx, tenantID, reg.ID, registries.NPM, "left-pad", "1.0.0", tombstones.KindRemoved, "r", "u"); err != nil {
		t.Fatalf("Add removed: %v", err)
	}
	// A purge raises the tombstone to purged and keeps the first reason.
	p, created, err := e.ts.Add(ctx, tenantID, reg.ID, registries.NPM, "left-pad", "v1.0.0+b", tombstones.KindPurged, "purged", "u2")
	if err != nil || created || p.Kind != tombstones.KindPurged || p.Reason != "r" {
		t.Fatalf("purge: %+v, created=%v, %v", p, created, err)
	}
	// Adding removed again never downgrades it.
	d, _, err := e.ts.Add(ctx, tenantID, reg.ID, registries.NPM, "left-pad", "1.0.0", tombstones.KindRemoved, "", "")
	if err != nil || d.Kind != tombstones.KindPurged {
		t.Fatalf("downgrade: %+v, %v", d, err)
	}
	// A restore clears removed tombstones only.
	cleared, err := e.ts.ClearRemoved(ctx, tenantID, reg.ID, registries.NPM, "left-pad", "1.0.0")
	if err != nil || cleared {
		t.Fatalf("ClearRemoved(purged) = %v, %v", cleared, err)
	}
	if ok, _ := e.ts.IsTombstoned(ctx, tenantID, reg.ID, registries.NPM, "left-pad", "1.0.0"); !ok {
		t.Fatalf("a purged tombstone was cleared")
	}

	// The database itself refuses to rewrite or revert a tombstone.
	for _, stmt := range []string{
		`UPDATE registry_tombstones SET kind = 'removed' WHERE registry_id = ?`,
		`UPDATE registry_tombstones SET version_key = '9.9.9' WHERE registry_id = ?`,
		`UPDATE registry_tombstones SET reason = 'rewritten' WHERE registry_id = ?`,
	} {
		if _, err := e.db.ExecContext(ctx, stmt, reg.ID); err == nil {
			t.Errorf("%q succeeded", stmt)
		}
	}
}

func TestClearRemoved(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	reg := e.hosted(t, tenantID, registries.Docker)
	other := e.hosted(t, tenantID, registries.Docker)
	digest := "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	if cleared, err := e.ts.ClearRemoved(ctx, tenantID, reg.ID, registries.Docker, "team/app", digest); err != nil || cleared {
		t.Fatalf("ClearRemoved(none) = %v, %v", cleared, err)
	}
	for _, r := range []registries.Registry{reg, other} {
		if _, _, err := e.ts.Add(ctx, tenantID, r.ID, registries.Docker, "team/app", digest, tombstones.KindRemoved, "", ""); err != nil {
			t.Fatalf("Add: %v", err)
		}
	}
	// Restoring the image clears its digest tombstone so it can be pushed
	// again, in this registry only.
	if cleared, err := e.ts.ClearRemoved(ctx, tenantID, reg.ID, registries.Docker, "Team/App", digest); err != nil || !cleared {
		t.Fatalf("ClearRemoved = %v, %v", cleared, err)
	}
	if ok, _ := e.ts.IsTombstoned(ctx, tenantID, reg.ID, registries.Docker, "team/app", digest); ok {
		t.Fatalf("tombstone survived ClearRemoved")
	}
	if ok, _ := e.ts.IsTombstoned(ctx, tenantID, other.ID, registries.Docker, "team/app", digest); !ok {
		t.Fatalf("ClearRemoved cleared another registry's tombstone")
	}
	// A removal can be recorded again after the restore.
	if _, created, err := e.ts.Add(ctx, tenantID, reg.ID, registries.Docker, "team/app", digest, tombstones.KindRemoved, "", ""); err != nil || !created {
		t.Fatalf("re-Add: created=%v, %v", created, err)
	}
}

func TestTenantScoping(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantA, tenantB := e.tenant(t), e.tenant(t)
	regA := e.hosted(t, tenantA, registries.Cargo)
	if _, _, err := e.ts.Add(ctx, tenantA, regA.ID, registries.Cargo, "serde", "1.0.0", tombstones.KindRemoved, "", ""); err != nil {
		t.Fatalf("Add: %v", err)
	}

	if _, _, err := e.ts.Add(ctx, tenantB, regA.ID, registries.Cargo, "serde", "2.0.0", tombstones.KindRemoved, "", ""); !errors.Is(err, tombstones.ErrNotFound) {
		t.Fatalf("Add into another tenant's registry: got %v", err)
	}
	if ok, _ := e.ts.IsTombstoned(ctx, tenantB, regA.ID, registries.Cargo, "serde", "1.0.0"); ok {
		t.Fatalf("another tenant sees the tombstone")
	}
	if cleared, _ := e.ts.ClearRemoved(ctx, tenantB, regA.ID, registries.Cargo, "serde", "1.0.0"); cleared {
		t.Fatalf("another tenant cleared the tombstone")
	}
	if _, err := e.ts.List(ctx, tenantB, regA.ID, tombstones.Filter{}); !errors.Is(err, tombstones.ErrNotFound) {
		t.Fatalf("List of another tenant's registry: got %v", err)
	}
	if ok, _ := e.ts.IsTombstoned(ctx, tenantA, regA.ID, registries.Cargo, "serde", "1.0.0"); !ok {
		t.Fatalf("the tombstone is gone")
	}
}

func TestConcurrentAdds(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	reg := e.hosted(t, tenantID, registries.NuGet)

	spellings := []string{"1.0", "1.0.0", "1.0.0.0", "01.0.0", "1.0.0+a", "1.0.0+b"}
	var wg sync.WaitGroup
	var mu sync.Mutex
	created, ids := 0, map[string]bool{}
	for i := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			kind := tombstones.KindRemoved
			if i%4 == 0 {
				kind = tombstones.KindPurged
			}
			ts, c, err := e.ts.Add(ctx, tenantID, reg.ID, registries.NuGet, "Newtonsoft.Json", spellings[i%len(spellings)], kind, "", "")
			if err != nil {
				t.Errorf("Add: %v", err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			ids[ts.ID] = true
			if c {
				created++
			}
		}()
	}
	wg.Wait()
	if created != 1 || len(ids) != 1 {
		t.Fatalf("created %d rows, %d distinct ids; want exactly one", created, len(ids))
	}
	page, err := e.ts.List(ctx, tenantID, reg.ID, tombstones.Filter{})
	if err != nil || len(page.Records) != 1 || page.Records[0].Kind != tombstones.KindPurged {
		t.Fatalf("List: %+v, %v", page, err)
	}
}

func TestConcurrentClearAndPurge(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	reg := e.hosted(t, tenantID, registries.Cargo)

	// A restore races a purge: either the restore clears the tombstone and
	// the purge records a fresh purged one, or the purge wins and the
	// restore finds nothing to clear. The version is tombstoned at the end.
	for i := range 20 {
		version := strconv.Itoa(i) + ".0.0"
		if _, _, err := e.ts.Add(ctx, tenantID, reg.ID, registries.Cargo, "racer", version, tombstones.KindRemoved, "", ""); err != nil {
			t.Fatalf("Add: %v", err)
		}
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			if _, err := e.ts.ClearRemoved(ctx, tenantID, reg.ID, registries.Cargo, "racer", version); err != nil {
				t.Errorf("ClearRemoved: %v", err)
			}
		}()
		go func() {
			defer wg.Done()
			if _, _, err := e.ts.Add(ctx, tenantID, reg.ID, registries.Cargo, "racer", version, tombstones.KindPurged, "", ""); err != nil {
				t.Errorf("Add purged: %v", err)
			}
		}()
		wg.Wait()
		ok, _ := e.ts.IsTombstoned(ctx, tenantID, reg.ID, registries.Cargo, "racer", version)
		if !ok {
			t.Fatalf("version %s lost its purged tombstone", version)
		}
	}
}

func TestList(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	reg := e.hosted(t, tenantID, registries.NPM)
	for _, v := range []string{"1.0.0", "1.1.0", "2.0.0"} {
		if _, _, err := e.ts.Add(ctx, tenantID, reg.ID, registries.NPM, "@acme/web", v, tombstones.KindRemoved, "", ""); err != nil {
			t.Fatalf("Add: %v", err)
		}
	}
	if _, _, err := e.ts.Add(ctx, tenantID, reg.ID, registries.NPM, "other", "1.0.0", tombstones.KindPurged, "", ""); err != nil {
		t.Fatalf("Add: %v", err)
	}

	var seen []string
	cursor := ""
	for range 5 {
		page, err := e.ts.List(ctx, tenantID, reg.ID, tombstones.Filter{Limit: 2, Cursor: cursor})
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		for _, r := range page.Records {
			seen = append(seen, r.NameKey+"@"+r.VersionKey)
		}
		if !page.HasMore {
			break
		}
		cursor = page.NextCursor
	}
	want := []string{"@acme/web@1.0.0", "@acme/web@1.1.0", "@acme/web@2.0.0", "other@1.0.0"}
	if len(seen) != len(want) {
		t.Fatalf("paged = %v, want %v", seen, want)
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Fatalf("paged = %v, want %v", seen, want)
		}
	}

	byKind, _ := e.ts.List(ctx, tenantID, reg.ID, tombstones.Filter{Kind: tombstones.KindPurged})
	if len(byKind.Records) != 1 || byKind.Records[0].NameKey != "other" {
		t.Fatalf("kind filter: %+v", byKind.Records)
	}
	byName, _ := e.ts.List(ctx, tenantID, reg.ID, tombstones.Filter{Name: "@ACME/Web"})
	if len(byName.Records) != 3 {
		t.Fatalf("name filter: %+v", byName.Records)
	}
	if _, err := e.ts.List(ctx, tenantID, reg.ID, tombstones.Filter{Cursor: "%%%"}); !errors.Is(err, pagination.ErrInvalidCursor) {
		t.Fatalf("bad cursor: got %v", err)
	}
	if _, err := e.ts.List(ctx, tenantID, reg.ID, tombstones.Filter{Kind: "x"}); !errors.Is(err, tombstones.ErrInvalidKind) {
		t.Fatalf("bad kind: got %v", err)
	}
}
