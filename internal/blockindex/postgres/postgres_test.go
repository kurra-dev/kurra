package postgres_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/blockindex"
	blockindexpg "github.com/kurra-dev/kurra/internal/blockindex/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	"github.com/kurra-dev/kurra/internal/policy"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

func setup(t *testing.T) (*blockindexpg.Store, *bun.DB, func() string) {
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
	orgs := orgpg.New(database)
	tenancy := tenancypg.New(database, rbacpg.New(database))
	newTenant := func() string {
		t.Helper()
		organization, err := orgs.CreateOrganization(ctx, "Acme")
		if err != nil {
			t.Fatalf("CreateOrganization: %v", err)
		}
		tenant, err := tenancy.CreateTenant(ctx, organization.ID, "Team", "blockindex-"+strconv.FormatInt(time.Now().UnixNano(), 36))
		if err != nil {
			t.Fatalf("CreateTenant: %v", err)
		}
		return tenant.ID
	}
	return blockindexpg.New(database), database, newTenant
}

func TestStore_UpsertCountsAndReactivates(t *testing.T) {
	store, database, newTenant := setup(t)
	ctx := context.Background()
	tenantID := newTenant()
	at := time.Date(2026, 10, 8, 9, 0, 0, 0, time.UTC)
	e := blockindex.Event{
		TenantID: tenantID, Ecosystem: "npm", Name: "left-pad", Version: "1.3.0", Path: "left-pad-1.3.0.tgz",
		Gate: policy.GateAdvisory, Decision: policy.Block, Reasons: []string{"high"}, References: []string{"GHSA-1"},
	}
	if err := store.Upsert(ctx, e, 1, at); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	if err := store.Upsert(ctx, e, 3, at.Add(time.Minute)); err != nil {
		t.Fatalf("second Upsert: %v", err)
	}

	page, err := store.List(ctx, tenantID, blockindex.Filter{})
	if err != nil || len(page.Entries) != 1 {
		t.Fatalf("List = %+v, %v; want one entry", page, err)
	}
	got := page.Entries[0]
	if got.BlockCount != 4 || got.Status != blockindex.StatusActive ||
		!got.FirstBlockedAt.Equal(at) || !got.LastBlockedAt.Equal(at.Add(time.Minute)) || got.References[0] != "GHSA-1" {
		t.Fatalf("entry = %+v", got)
	}

	// A refusal means nothing resolved or excepted the entry: it is active again.
	if _, err := database.NewRaw(`UPDATE blocked_artifacts SET status = 'resolved', resolved_at = now() WHERE id = ?`, got.ID).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.Upsert(ctx, e, 1, at.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if again, _ := store.Get(ctx, tenantID, got.ID); again.Status != blockindex.StatusActive || again.ResolvedAt != nil {
		t.Errorf("after a new refusal: %+v, want active", again)
	}
}

// Refusals counted earlier and written later must add to the count without
// undoing an exception or a resolution that has happened since.
func TestStore_BacklogKeepsStatus(t *testing.T) {
	store, _, newTenant := setup(t)
	ctx := context.Background()
	tenantID := newTenant()
	at := time.Date(2026, 10, 8, 9, 0, 0, 0, time.UTC)
	e := blockindex.Event{
		TenantID: tenantID, Ecosystem: "npm", Name: "multer", Version: "2.2.0", Path: "multer-2.2.0.tgz",
		Gate: policy.GateAdvisory, Decision: policy.Block,
	}
	if err := store.Upsert(ctx, e, 1, at); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkExcepted(ctx, tenantID, "npm", "multer", "", []string{policy.GateAdvisory}, true); err != nil {
		t.Fatal(err)
	}

	backlog := e
	backlog.Backlog = true
	if err := store.Upsert(ctx, backlog, 4, at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	page, _ := store.List(ctx, tenantID, blockindex.Filter{})
	if got := page.Entries[0]; got.Status != blockindex.StatusExcepted || got.BlockCount != 5 {
		t.Fatalf("after a backlog write: status %s, count %d; want excepted, 5", got.Status, got.BlockCount)
	}

	// A fresh refusal still reactivates it.
	if err := store.Upsert(ctx, e, 1, at.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	page, _ = store.List(ctx, tenantID, blockindex.Filter{})
	if got := page.Entries[0]; got.Status != blockindex.StatusActive || got.BlockCount != 6 {
		t.Fatalf("after a fresh refusal: status %s, count %d; want active, 6", got.Status, got.BlockCount)
	}
}

func TestStore_Resolve(t *testing.T) {
	store, _, newTenant := setup(t)
	ctx := context.Background()
	tenantID, other := newTenant(), newTenant()
	at := time.Date(2026, 10, 8, 9, 0, 0, 0, time.UTC)
	add := func(tenant, name, version, gate string) {
		t.Helper()
		err := store.Upsert(ctx, blockindex.Event{
			TenantID: tenant, Ecosystem: "npm", Name: name, Version: version, Path: name + "-" + version + ".tgz",
			Gate: gate, Decision: policy.Block,
		}, 1, at)
		if err != nil {
			t.Fatal(err)
		}
	}
	add(tenantID, "left-pad", "1.0.0", policy.GateGovernance)
	add(tenantID, "left-pad", "2.0.0", policy.GateGovernance)
	add(tenantID, "left-pad", "1.0.0", policy.GateAdvisory)
	add(tenantID, "other", "1.0.0", policy.GateGovernance)
	add(other, "left-pad", "1.0.0", policy.GateGovernance)
	if err := store.MarkExcepted(ctx, tenantID, "npm", "left-pad", "2.0.0", []string{policy.GateGovernance}, true); err != nil {
		t.Fatal(err)
	}

	status := func(tenant, name, version, gate string) string {
		t.Helper()
		page, err := store.List(ctx, tenant, blockindex.Filter{})
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range page.Entries {
			if e.Name == name && e.Version == version && e.Gate == gate {
				return e.Status
			}
		}
		t.Fatalf("no entry %s %s %s", name, version, gate)
		return ""
	}

	// One version of one package, one gate.
	if err := store.Resolve(ctx, tenantID, "npm", "left-pad", "1.0.0", []string{policy.GateGovernance}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ tenant, name, version, gate, want string }{
		{tenantID, "left-pad", "1.0.0", policy.GateGovernance, blockindex.StatusResolved},
		{tenantID, "left-pad", "2.0.0", policy.GateGovernance, blockindex.StatusExcepted},
		{tenantID, "left-pad", "1.0.0", policy.GateAdvisory, blockindex.StatusActive},
		{tenantID, "other", "1.0.0", policy.GateGovernance, blockindex.StatusActive},
		{other, "left-pad", "1.0.0", policy.GateGovernance, blockindex.StatusActive},
	} {
		if got := status(c.tenant, c.name, c.version, c.gate); got != c.want {
			t.Errorf("%s %s %s: %s, want %s", c.name, c.version, c.gate, got, c.want)
		}
	}

	// A whole package resolves every version, active or excepted.
	if err := store.Resolve(ctx, tenantID, "npm", "left-pad", "", []string{policy.GateGovernance}); err != nil {
		t.Fatal(err)
	}
	if got := status(tenantID, "left-pad", "2.0.0", policy.GateGovernance); got != blockindex.StatusResolved {
		t.Errorf("excepted version after a whole-package resolve: %s", got)
	}

	// A resolved entry stops hiding the version, and a refusal brings it back.
	files, err := store.ActiveVersions(ctx, tenantID, "npm", "left-pad")
	if err != nil || len(files) != 1 || files[0].Version != "1.0.0" {
		t.Fatalf("active versions = %+v, %v; want only the advisory-refused 1.0.0", files, err)
	}
	if err := store.Resolve(ctx, tenantID, "npm", "left-pad", "", nil); err != nil {
		t.Errorf("Resolve with no gates must be a no-op, got %v", err)
	}
}

func TestStore_OpenStatusAndPrune(t *testing.T) {
	store, database, newTenant := setup(t)
	ctx := context.Background()
	tenantID := newTenant()
	for _, gate := range []string{policy.GateAdvisory, policy.GateLicense, policy.GateMinAge} {
		e := blockindex.Event{TenantID: tenantID, Ecosystem: "npm", Name: "open-" + gate, Version: "1.0.0", Gate: gate, Decision: policy.Block}
		if err := store.Upsert(ctx, e, 1, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	page, err := store.List(ctx, tenantID, blockindex.Filter{Gates: []string{policy.GateAdvisory}})
	if err != nil || len(page.Entries) != 1 {
		t.Fatalf("List = %+v, %v", page, err)
	}
	advisoryID := page.Entries[0].ID

	open, err := store.ListOpen(ctx, []string{policy.GateAdvisory, policy.GateLicense}, "", 1000)
	if err != nil {
		t.Fatal(err)
	}
	var mine int
	for _, e := range open {
		if e.TenantID == tenantID {
			mine++
		}
		if e.Gate == policy.GateMinAge {
			t.Errorf("ListOpen returned a gate it was not asked for: %+v", e)
		}
	}
	if mine != 2 {
		t.Fatalf("ListOpen found %d of this tenant's entries, want 2", mine)
	}

	resolved, err := store.SetStatus(ctx, tenantID, advisoryID, blockindex.StatusResolved)
	if err != nil || resolved.Status != blockindex.StatusResolved || resolved.ResolvedAt == nil {
		t.Fatalf("SetStatus = %+v, %v", resolved, err)
	}
	if _, err := store.SetStatus(ctx, newTenant(), advisoryID, blockindex.StatusActive); !errors.Is(err, blockindex.ErrNotFound) {
		t.Errorf("another tenant's SetStatus err = %v, want ErrNotFound", err)
	}

	if _, err := database.NewRaw(`UPDATE blocked_artifacts SET resolved_at = now() - interval '40 days' WHERE id = ?`, advisoryID).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	n, err := store.PruneResolved(ctx, time.Now().Add(-blockindex.ResolvedRetention))
	if err != nil || n < 1 {
		t.Fatalf("PruneResolved = %d, %v", n, err)
	}
	if _, err := store.Get(ctx, tenantID, advisoryID); !errors.Is(err, blockindex.ErrNotFound) {
		t.Errorf("pruned entry still present: %v", err)
	}
}

func TestStore_ActiveVersions(t *testing.T) {
	store, _, newTenant := setup(t)
	ctx := context.Background()
	tenantID := newTenant()
	for _, ev := range []blockindex.Event{
		{TenantID: tenantID, Ecosystem: "npm", Name: "pkg", Version: "1.0.0", Path: "pkg-1.0.0.tgz", Gate: policy.GateAdvisory, Decision: policy.Block},
		{TenantID: tenantID, Ecosystem: "npm", Name: "pkg", Version: "1.0.0", Path: "pkg-1.0.0.tgz", Gate: policy.GateLicense, Decision: policy.Block},
		{TenantID: tenantID, Ecosystem: "npm", Name: "pkg", Version: "2.0.0", Path: "pkg-2.0.0.tgz", Gate: policy.GateAdvisory, Decision: policy.Block},
		{TenantID: tenantID, Ecosystem: "npm", Name: "other", Version: "1.0.0", Gate: policy.GateAdvisory, Decision: policy.Block},
	} {
		if err := store.Upsert(ctx, ev, 1, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.MarkExcepted(ctx, tenantID, "npm", "pkg", "2.0.0", []string{policy.GateAdvisory}, true); err != nil {
		t.Fatal(err)
	}
	// A too-new version is the age rule's to hide, not the index's.
	if err := store.Upsert(ctx, blockindex.Event{TenantID: tenantID, Ecosystem: "npm", Name: "pkg", Version: "3.0.0", Gate: policy.GateMinAge, Decision: policy.Block}, 1, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err := store.ActiveVersions(ctx, tenantID, "npm", "pkg")
	if err != nil || len(got) != 1 || got[0].Version != "1.0.0" || got[0].Path != "pkg-1.0.0.tgz" {
		t.Fatalf("ActiveVersions = %+v, %v; want only 1.0.0 once", got, err)
	}

	// A listing that hid them counts against the hidden entries only, apart
	// from their refused downloads.
	later := time.Now().Add(time.Hour)
	if err := store.TouchListed(ctx, tenantID, "npm", "pkg", 3, later); err != nil {
		t.Fatal(err)
	}
	page, err := store.List(ctx, tenantID, blockindex.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range page.Entries {
		touched := e.LastBlockedAt.Equal(later.Truncate(time.Microsecond))
		listed := e.Name == "pkg" && e.Status == blockindex.StatusActive && e.Gate != policy.GateMinAge
		if touched != listed || (listed && (e.HiddenCount != 3 || e.BlockCount != 1)) {
			t.Errorf("%s@%s %s %s: blocked %d, hidden %d, last %v", e.Name, e.Version, e.Gate, e.Status, e.BlockCount, e.HiddenCount, e.LastBlockedAt)
		}
	}
}

func TestStore_ResolveAged(t *testing.T) {
	store, _, newTenant := setup(t)
	ctx := context.Background()
	tenantID := newTenant()
	now := time.Now()
	past, future := now.Add(-time.Hour), now.Add(time.Hour)
	for version, at := range map[string]*time.Time{"1.0.0": &past, "2.0.0": &future, "3.0.0": nil} {
		ev := blockindex.Event{TenantID: tenantID, Ecosystem: "npm", Name: "aged", Version: version, Gate: policy.GateMinAge, Decision: policy.Block, AvailableAt: at}
		if err := store.Upsert(ctx, ev, 1, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.ResolveAged(ctx, now); err != nil {
		t.Fatal(err)
	}
	page, err := store.List(ctx, tenantID, blockindex.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, e := range page.Entries {
		got[e.Version] = e.Status
	}
	if got["1.0.0"] != blockindex.StatusResolved || got["2.0.0"] != blockindex.StatusActive || got["3.0.0"] != blockindex.StatusActive {
		t.Fatalf("statuses = %v", got)
	}
}

func TestStore_MarkExcepted(t *testing.T) {
	store, _, newTenant := setup(t)
	ctx := context.Background()
	tenantID := newTenant()
	at := time.Now()
	for _, ev := range []blockindex.Event{
		{TenantID: tenantID, Ecosystem: "npm", Name: "pkg", Version: "1.0.0", Gate: policy.GateAdvisory, Decision: policy.Block},
		{TenantID: tenantID, Ecosystem: "npm", Name: "pkg", Version: "2.0.0", Gate: policy.GateAdvisory, Decision: policy.Block},
		{TenantID: tenantID, Ecosystem: "npm", Name: "pkg", Version: "1.0.0", Gate: policy.GateMinAge, Decision: policy.Block},
	} {
		if err := store.Upsert(ctx, ev, 1, at); err != nil {
			t.Fatal(err)
		}
	}
	statuses := func() map[string]string {
		page, err := store.List(ctx, tenantID, blockindex.Filter{})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, e := range page.Entries {
			out[e.Version+"/"+e.Gate] = e.Status
		}
		return out
	}

	if err := store.MarkExcepted(ctx, tenantID, "npm", "pkg", "1.0.0", []string{policy.GateAdvisory}, true); err != nil {
		t.Fatal(err)
	}
	got := statuses()
	if got["1.0.0/advisory"] != "excepted" || got["2.0.0/advisory"] != "active" || got["1.0.0/min_age"] != "active" {
		t.Fatalf("after a version exception: %v", got)
	}

	if err := store.MarkExcepted(ctx, tenantID, "npm", "pkg", "", []string{policy.GateAdvisory}, true); err != nil {
		t.Fatal(err)
	}
	if got := statuses(); got["2.0.0/advisory"] != "excepted" {
		t.Fatalf("a whole-package exception missed 2.0.0: %v", got)
	}

	if err := store.MarkExcepted(ctx, tenantID, "npm", "pkg", "", []string{policy.GateAdvisory}, false); err != nil {
		t.Fatal(err)
	}
	if got := statuses(); got["1.0.0/advisory"] != "active" || got["2.0.0/advisory"] != "active" {
		t.Fatalf("after clearing: %v", got)
	}
}

func TestStore_ListFiltersPagesAndScopesToTenant(t *testing.T) {
	store, _, newTenant := setup(t)
	ctx := context.Background()
	tenantID, otherTenant := newTenant(), newTenant()
	base := time.Date(2026, 10, 8, 9, 0, 0, 0, time.UTC)
	for i, gate := range []string{policy.GateAdvisory, policy.GateLicense, policy.GateMinAge} {
		e := blockindex.Event{TenantID: tenantID, Ecosystem: "npm", Name: "pkg-" + gate, Version: "1.0.0", Gate: gate, Decision: policy.Block}
		if err := store.Upsert(ctx, e, 1, base.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Upsert(ctx, blockindex.Event{TenantID: otherTenant, Ecosystem: "npm", Name: "pkg-advisory", Gate: policy.GateAdvisory, Decision: policy.Block}, 1, base); err != nil {
		t.Fatal(err)
	}

	first, err := store.List(ctx, tenantID, blockindex.Filter{Limit: 2})
	if err != nil || len(first.Entries) != 2 || first.NextCursor == "" || first.Entries[0].Gate != policy.GateMinAge {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	second, err := store.List(ctx, tenantID, blockindex.Filter{Limit: 2, Cursor: first.NextCursor})
	if err != nil || len(second.Entries) != 1 || second.NextCursor != "" || second.Entries[0].Gate != policy.GateAdvisory {
		t.Fatalf("second page = %+v, %v", second, err)
	}

	filtered, err := store.List(ctx, tenantID, blockindex.Filter{Gates: []string{policy.GateLicense}, Q: "LICENSE"})
	if err != nil || len(filtered.Entries) != 1 || filtered.Entries[0].Gate != policy.GateLicense {
		t.Fatalf("filtered = %+v, %v", filtered, err)
	}

	if _, err := store.Get(ctx, otherTenant, first.Entries[0].ID); !errors.Is(err, blockindex.ErrNotFound) {
		t.Errorf("another tenant's Get err = %v, want ErrNotFound", err)
	}
	if _, err := store.Get(ctx, tenantID, "not-a-uuid"); !errors.Is(err, blockindex.ErrNotFound) {
		t.Errorf("malformed id err = %v, want ErrNotFound", err)
	}
	if _, err := store.List(ctx, tenantID, blockindex.Filter{Cursor: "!!"}); err == nil {
		t.Error("malformed cursor accepted")
	}
}
