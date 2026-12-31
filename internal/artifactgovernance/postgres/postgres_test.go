package postgres_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/artifactgovernance"
	artifactgovernancepg "github.com/kurra-dev/kurra/internal/artifactgovernance/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/policy"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registry"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// connectAndMigrate self-skips with KURRA_TEST_DATABASE_URL unset, like
// every other internal/*/postgres package's Postgres-backed tests.
func connectAndMigrate(t *testing.T) (*artifactgovernancepg.Store, string) {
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

	// A real tenants row is required — artifact_governance_overrides.
	// tenant_id is a foreign key (ON DELETE CASCADE).
	orgStore := orgpg.New(database)
	rbacStore := rbacpg.New(database)
	tenancyStore := tenancypg.New(database, rbacStore)

	organization, err := orgStore.CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Acme", uniqueSlug(t))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}

	return artifactgovernancepg.New(database), tenant.ID
}

func uniqueSlug(t *testing.T) string {
	t.Helper()
	return "ag-test-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}

func uniqueName(t *testing.T) string {
	t.Helper()
	return "kurra-test-pkg-" + t.Name()
}

// A scoped exception keeps its scope, accepted advisories and expiry, and an
// expired one is ignored, falling back to a whole-package override.
func TestStore_ExceptionRoundTripsAndExpires(t *testing.T) {
	store, tenantID := connectAndMigrate(t)
	ctx := context.Background()
	name := uniqueName(t)
	future := time.Now().Add(time.Hour).UTC().Truncate(time.Microsecond)

	if _, err := store.SetOverride(ctx, tenantID, artifactgovernance.Override{
		Ecosystem: "npm", Name: name, Version: "1.0.0", Decision: policy.Allow, Reason: "false positive",
		Scope: policy.GateAdvisory, AcceptedAdvisoryIDs: []string{"GHSA-1"}, ExpiresAt: &future,
	}); err != nil {
		t.Fatalf("SetOverride: %v", err)
	}
	art := registry.Artifact{Ecosystem: "npm", Name: name, Version: "1.0.0"}
	got, found, err := store.GetOverride(ctx, tenantID, art)
	if err != nil || !found {
		t.Fatalf("GetOverride = %v, %v", found, err)
	}
	if got.Scope != policy.GateAdvisory || len(got.AcceptedAdvisoryIDs) != 1 || got.ExpiresAt == nil || !got.ExpiresAt.Equal(future) {
		t.Fatalf("override = %+v", got)
	}

	if _, err := store.SetOverride(ctx, tenantID, artifactgovernance.Override{Ecosystem: "npm", Name: name, Decision: policy.Block}); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Minute)
	if _, err := store.SetOverride(ctx, tenantID, artifactgovernance.Override{
		Ecosystem: "npm", Name: name, Version: "1.0.0", Decision: policy.Allow, Reason: "r", ExpiresAt: &past,
	}); err != nil {
		t.Fatal(err)
	}
	got, found, err = store.GetOverride(ctx, tenantID, art)
	if err != nil || !found || got.Decision != policy.Block {
		t.Fatalf("after the exception expired: %+v, %v, %v; want the whole-package block", got, found, err)
	}

	if _, err := store.SetOverride(ctx, tenantID, artifactgovernance.Override{
		Ecosystem: "npm", Name: name, Version: "2.0.0", Decision: policy.Block, Scope: policy.GateAdvisory,
	}); err == nil {
		t.Error("a scoped block was stored; the constraint must refuse it")
	}
}

// TestStore_AllowDecisionRoundTrips is Part 1's regression test: the
// migration's CHECK constraint allows 'allow' rows, and
// decisionFromString must map them back to policy.Allow, not silently
// coerce them to policy.Block.
func TestStore_AllowDecisionRoundTrips(t *testing.T) {
	store, tenantID := connectAndMigrate(t)
	ctx := context.Background()
	name := uniqueName(t)

	written, err := store.SetOverride(ctx, tenantID, artifactgovernance.Override{
		Ecosystem: "npm",
		Name:      name,
		Version:   "1.0.0",
		Decision:  policy.Allow,
		Reason:    "reviewed, safe",
	})
	if err != nil {
		t.Fatalf("SetOverride: %v", err)
	}
	if written.Decision != policy.Allow {
		t.Fatalf("SetOverride returned Decision = %v, want Allow", written.Decision)
	}

	got, found, err := store.GetOverride(ctx, tenantID, registry.Artifact{Ecosystem: "npm", Name: name, Version: "1.0.0"})
	if err != nil {
		t.Fatalf("GetOverride: %v", err)
	}
	if !found {
		t.Fatalf("expected a hit after SetOverride")
	}
	if got.Decision != policy.Allow {
		t.Fatalf("GetOverride Decision = %v, want Allow — decisionFromString must not coerce 'allow' rows to Block", got.Decision)
	}
}

// An exception can be limited to each check a gate names; the scope column is
// constrained, so a gate added without a migration would be refused here.
func TestStore_ExceptionScopeAcceptsEveryGate(t *testing.T) {
	store, tenantID := connectAndMigrate(t)
	ctx := context.Background()
	for _, scope := range artifactgovernance.Scopes {
		name := uniqueName(t)
		if _, err := store.SetOverride(ctx, tenantID, artifactgovernance.Override{
			Ecosystem: "npm", Name: name, Version: "1.0.0", Decision: policy.Allow, Scope: scope, Reason: "reviewed",
		}); err != nil {
			t.Errorf("scope %q: %v", scope, err)
			continue
		}
		got, found, err := store.GetOverride(ctx, tenantID, registry.Artifact{Ecosystem: "npm", Name: name, Version: "1.0.0"})
		if err != nil || !found || got.Scope != scope {
			t.Errorf("scope %q read back as %+v, %v, %v", scope, got, found, err)
		}
	}
}

func TestStore_BlockStillRoundTrips(t *testing.T) {
	store, tenantID := connectAndMigrate(t)
	ctx := context.Background()

	for _, decision := range []policy.Decision{policy.Block} {
		decision := decision
		t.Run(decision.String(), func(t *testing.T) {
			name := uniqueName(t)
			if _, err := store.SetOverride(ctx, tenantID, artifactgovernance.Override{
				Ecosystem: "npm", Name: name, Version: "1.0.0", Decision: decision,
			}); err != nil {
				t.Fatalf("SetOverride: %v", err)
			}
			got, found, err := store.GetOverride(ctx, tenantID, registry.Artifact{Ecosystem: "npm", Name: name, Version: "1.0.0"})
			if err != nil || !found {
				t.Fatalf("GetOverride: %v, found=%v", err, found)
			}
			if got.Decision != decision {
				t.Fatalf("Decision = %v, want %v", got.Decision, decision)
			}
		})
	}
}

// newUser creates a real user (set_by is a foreign key to users) in
// tenantID's organization and returns its id.
func newUser(t *testing.T, tenantID, email string) string {
	t.Helper()
	ctx := context.Background()
	database, err := db.Connect(ctx, os.Getenv("KURRA_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	var orgID string
	if err := database.NewRaw("SELECT organization_id FROM tenants WHERE id = ?", tenantID).Scan(ctx, &orgID); err != nil {
		t.Fatalf("org lookup: %v", err)
	}
	u, err := tenancypg.New(database, rbacpg.New(database)).CreateUser(ctx, orgID, email)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	return u.ID
}

func seedList(t *testing.T, store *artifactgovernancepg.Store, tenantID string, rows []artifactgovernance.Override) {
	t.Helper()
	for _, r := range rows {
		if _, err := store.SetOverride(context.Background(), tenantID, r); err != nil {
			t.Fatalf("SetOverride %s: %v", r.Name, err)
		}
		time.Sleep(3 * time.Millisecond) // distinct set_at, in insertion order
	}
}

func names(p artifactgovernance.Page) []string {
	out := make([]string, len(p.Rows))
	for i, r := range p.Rows {
		out[i] = r.Name
	}
	return out
}

func eq(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestStore_ListOverridesPage_FiltersSortAndSetBy(t *testing.T) {
	store, tenantID := connectAndMigrate(t)
	ctx := context.Background()
	ada := newUser(t, tenantID, "ada-"+uniqueSlug(t)+"@example.com")
	bob := newUser(t, tenantID, "bob-"+uniqueSlug(t)+"@example.com")
	seedList(t, store, tenantID, []artifactgovernance.Override{
		{Ecosystem: "npm", Name: "bravo", Decision: policy.Allow, Reason: "Suspicious 100%_x", SetBy: ada},
		{Ecosystem: "pypi", Name: "alpha", Version: "1.0", Decision: policy.Block, Reason: "malware", SetBy: bob},
		{Ecosystem: "npm", Name: "charlie", Decision: policy.Allow, Reason: "", SetBy: bob},
		{Ecosystem: "cargo", Name: "delta", Decision: policy.Block}, // automated: no setter
	})

	list := func(f artifactgovernance.ListFilter) artifactgovernance.Page {
		t.Helper()
		p, err := store.ListOverridesPage(ctx, tenantID, f)
		if err != nil {
			t.Fatalf("ListOverridesPage(%+v): %v", f, err)
		}
		return p
	}

	if p := list(artifactgovernance.ListFilter{Desc: true}); !eq(names(p), []string{"delta", "charlie", "alpha", "bravo"}) || p.Total != 4 || p.HasMore {
		t.Fatalf("default order (set_at desc): %v total %d", names(p), p.Total)
	}
	if p := list(artifactgovernance.ListFilter{}); !eq(names(p), []string{"bravo", "alpha", "charlie", "delta"}) {
		t.Fatalf("set_at asc: %v", names(p))
	}
	if p := list(artifactgovernance.ListFilter{Sort: artifactgovernance.SortName}); !eq(names(p), []string{"alpha", "bravo", "charlie", "delta"}) {
		t.Fatalf("name asc: %v", names(p))
	}
	if p := list(artifactgovernance.ListFilter{Decisions: []policy.Decision{policy.Allow}}); !eq(names(p), []string{"bravo", "charlie"}) || p.Total != 2 {
		t.Fatalf("decision: %v", names(p))
	}
	if p := list(artifactgovernance.ListFilter{Ecosystems: []string{"npm", "cargo"}, Sort: artifactgovernance.SortName}); !eq(names(p), []string{"bravo", "charlie", "delta"}) {
		t.Fatalf("ecosystem: %v", names(p))
	}
	// LIKE metacharacters are literal.
	if p := list(artifactgovernance.ListFilter{Query: "100%_"}); !eq(names(p), []string{"bravo"}) {
		t.Fatalf("q literal: %v", names(p))
	}
	if p := list(artifactgovernance.ListFilter{Query: "ALPH"}); !eq(names(p), []string{"alpha"}) {
		t.Fatalf("q name ci: %v", names(p))
	}
	if p := list(artifactgovernance.ListFilter{Query: "malw"}); !eq(names(p), []string{"alpha"}) {
		t.Fatalf("q reason: %v", names(p))
	}
	if p := list(artifactgovernance.ListFilter{SetBy: []string{bob}, Sort: artifactgovernance.SortName}); !eq(names(p), []string{"alpha", "charlie"}) {
		t.Fatalf("set_by id: %v", names(p))
	}
	if p := list(artifactgovernance.ListFilter{SetBy: []string{artifactgovernance.SetByAutomated}}); !eq(names(p), []string{"delta"}) {
		t.Fatalf("set_by automated: %v", names(p))
	}
	p := list(artifactgovernance.ListFilter{SetBy: []string{ada, artifactgovernance.SetByAutomated}, Sort: artifactgovernance.SortName})
	if !eq(names(p), []string{"bravo", "delta"}) {
		t.Fatalf("set_by id+automated: %v", names(p))
	}
	if p.Rows[0].SetBy != ada || p.Rows[0].SetByName == "" || p.Rows[1].SetBy != "" || p.Rows[1].SetByName != "" {
		t.Fatalf("set_by id/name: %+v", p.Rows)
	}
}

func TestStore_ListOverridesPage_KeysetPagingIsStableUnderEverySort(t *testing.T) {
	store, tenantID := connectAndMigrate(t)
	ctx := context.Background()
	var rows []artifactgovernance.Override
	for _, n := range []string{"e", "b", "a", "d", "c", "b2", "a2"} {
		rows = append(rows, artifactgovernance.Override{Ecosystem: "npm", Name: n, Decision: policy.Allow})
	}
	// Same name in two ecosystems and one identical set_at (one statement
	// can't do that, so name collisions cover the tiebreak).
	rows = append(rows, artifactgovernance.Override{Ecosystem: "pypi", Name: "a", Decision: policy.Allow})
	seedList(t, store, tenantID, rows)

	for _, sortKey := range []string{artifactgovernance.SortSetAt, artifactgovernance.SortName} {
		for _, desc := range []bool{false, true} {
			full, err := store.ListOverridesPage(ctx, tenantID, artifactgovernance.ListFilter{Sort: sortKey, Desc: desc})
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			cursor := ""
			for i := 0; i < 20; i++ {
				p, err := store.ListOverridesPage(ctx, tenantID, artifactgovernance.ListFilter{Sort: sortKey, Desc: desc, Limit: 3, Cursor: cursor})
				if err != nil {
					t.Fatalf("%s desc=%v: %v", sortKey, desc, err)
				}
				if p.Total != len(full.Rows) {
					t.Fatalf("total %d, want %d (independent of the cursor)", p.Total, len(full.Rows))
				}
				for _, r := range p.Rows {
					got = append(got, r.Ecosystem+"/"+r.Name)
				}
				if !p.HasMore {
					if p.NextCursor != "" {
						t.Fatal("next_cursor must be empty on the last page")
					}
					break
				}
				cursor = p.NextCursor
			}
			var want []string
			for _, r := range full.Rows {
				want = append(want, r.Ecosystem+"/"+r.Name)
			}
			if !eq(got, want) {
				t.Fatalf("%s desc=%v: paged %v, full %v", sortKey, desc, got, want)
			}
		}
	}

	// A cursor from one sort is rejected under another, and garbage too.
	p, _ := store.ListOverridesPage(ctx, tenantID, artifactgovernance.ListFilter{Sort: artifactgovernance.SortName, Limit: 1})
	for _, bad := range []string{p.NextCursor, "garbage", pagination.Encode("set_at", "not-a-time", "0b6a3c3e-6f5a-4d2a-9d4c-1e2f3a4b5c6d")} {
		_, err := store.ListOverridesPage(ctx, tenantID, artifactgovernance.ListFilter{Sort: artifactgovernance.SortSetAt, Limit: 1, Cursor: bad})
		if !errors.Is(err, pagination.ErrInvalidCursor) {
			t.Fatalf("cursor %q: err %v, want ErrInvalidCursor", bad, err)
		}
	}
}

func TestStore_ApplyBatch_AllOrNothing(t *testing.T) {
	store, tenantID := connectAndMigrate(t)
	ctx := context.Background()
	user := newUser(t, tenantID, "batch-"+uniqueSlug(t)+"@example.com")
	seedList(t, store, tenantID, []artifactgovernance.Override{
		{Ecosystem: "npm", Name: "one", Decision: policy.Allow},
		{Ecosystem: "npm", Name: "two", Decision: policy.Allow},
	})

	out, err := store.ApplyBatch(ctx, tenantID, []artifactgovernance.BatchOp{
		{Clear: true, Override: artifactgovernance.Override{Ecosystem: "npm", Name: "one"}},
		{Override: artifactgovernance.Override{Ecosystem: "npm", Name: "two", Decision: policy.Block, Reason: "escalated", SetBy: user}},
		{Clear: true, Override: artifactgovernance.Override{Ecosystem: "npm", Name: "never-existed"}},
	})
	if err != nil {
		t.Fatalf("ApplyBatch: %v", err)
	}
	if out[1].Decision != policy.Block || out[1].SetBy != user {
		t.Fatalf("stored set result: %+v", out[1])
	}
	p, _ := store.ListOverridesPage(ctx, tenantID, artifactgovernance.ListFilter{})
	if !eq(names(p), []string{"two"}) || p.Rows[0].Decision != policy.Block {
		t.Fatalf("after batch: %v", names(p))
	}

	// A failing op (set_by is a uuid foreign key) rolls the whole batch back.
	_, err = store.ApplyBatch(ctx, tenantID, []artifactgovernance.BatchOp{
		{Clear: true, Override: artifactgovernance.Override{Ecosystem: "npm", Name: "two"}},
		{Override: artifactgovernance.Override{Ecosystem: "npm", Name: "three", Decision: policy.Block, SetBy: "0b6a3c3e-6f5a-4d2a-9d4c-1e2f3a4b5c6d"}},
	})
	if err == nil {
		t.Fatal("expected the foreign-key failure to fail the batch")
	}
	p, _ = store.ListOverridesPage(ctx, tenantID, artifactgovernance.ListFilter{})
	if !eq(names(p), []string{"two"}) {
		t.Fatalf("rollback must restore: %v", names(p))
	}
}
