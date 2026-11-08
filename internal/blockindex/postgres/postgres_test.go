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
	if err := store.MarkExcepted(ctx, tenantID, "npm", "multer", "", []string{policy.GateAdvisory}, true, blockindex.Change{}); err != nil {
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
	if err := store.MarkExcepted(ctx, tenantID, "npm", "left-pad", "2.0.0", []string{policy.GateGovernance}, true, blockindex.Change{}); err != nil {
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
	if err := store.Resolve(ctx, tenantID, "npm", "left-pad", "1.0.0", []string{policy.GateGovernance}, blockindex.Change{}); err != nil {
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
	if err := store.Resolve(ctx, tenantID, "npm", "left-pad", "", []string{policy.GateGovernance}, blockindex.Change{}); err != nil {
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
	if err := store.Resolve(ctx, tenantID, "npm", "left-pad", "", nil, blockindex.Change{}); err != nil {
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

	resolved, err := store.SetStatus(ctx, tenantID, advisoryID, blockindex.StatusResolved, blockindex.Change{})
	if err != nil || resolved.Status != blockindex.StatusResolved || resolved.ResolvedAt == nil {
		t.Fatalf("SetStatus = %+v, %v", resolved, err)
	}
	if _, err := store.SetStatus(ctx, newTenant(), advisoryID, blockindex.StatusActive, blockindex.Change{}); !errors.Is(err, blockindex.ErrNotFound) {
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
		{TenantID: tenantID, Ecosystem: "npm", Name: "pkg", Version: "1.0.0", Path: "pkg-1.0.0.tgz", Gate: policy.GateAdvisory, Decision: policy.Block, Reasons: []string{"Prototype pollution"}, References: []string{"GHSA-aaaa-bbbb-cccc"}},
		{TenantID: tenantID, Ecosystem: "npm", Name: "pkg", Version: "1.0.0", Path: "pkg-1.0.0.tgz", Gate: policy.GateLicense, Decision: policy.Block, Reasons: []string{"GPL-3.0 is not allowed"}},
		{TenantID: tenantID, Ecosystem: "npm", Name: "pkg", Version: "2.0.0", Path: "pkg-2.0.0.tgz", Gate: policy.GateAdvisory, Decision: policy.Block},
		{TenantID: tenantID, Ecosystem: "npm", Name: "other", Version: "1.0.0", Gate: policy.GateAdvisory, Decision: policy.Block},
	} {
		if err := store.Upsert(ctx, ev, 1, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.MarkExcepted(ctx, tenantID, "npm", "pkg", "2.0.0", []string{policy.GateAdvisory}, true, blockindex.Change{}); err != nil {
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
	if len(got[0].Reasons) != 2 || len(got[0].References) != 1 || got[0].References[0] != "GHSA-aaaa-bbbb-cccc" {
		t.Fatalf("1.0.0 reasons/references = %v / %v; want both gates' reasons and the advisory id", got[0].Reasons, got[0].References)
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

	if err := store.MarkExcepted(ctx, tenantID, "npm", "pkg", "1.0.0", []string{policy.GateAdvisory}, true, blockindex.Change{}); err != nil {
		t.Fatal(err)
	}
	got := statuses()
	if got["1.0.0/advisory"] != "excepted" || got["2.0.0/advisory"] != "active" || got["1.0.0/min_age"] != "active" {
		t.Fatalf("after a version exception: %v", got)
	}

	if err := store.MarkExcepted(ctx, tenantID, "npm", "pkg", "", []string{policy.GateAdvisory}, true, blockindex.Change{}); err != nil {
		t.Fatal(err)
	}
	if got := statuses(); got["2.0.0/advisory"] != "excepted" {
		t.Fatalf("a whole-package exception missed 2.0.0: %v", got)
	}

	if err := store.MarkExcepted(ctx, tenantID, "npm", "pkg", "", []string{policy.GateAdvisory}, false, blockindex.Change{}); err != nil {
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

// Who set a manual block and who or what moved an entry out of active are
// stored, named, and cleared when the entry is refused again.
func TestStore_Actors(t *testing.T) {
	store, database, newTenant := setup(t)
	ctx := context.Background()
	tenantID := newTenant()
	var orgID string
	if err := database.NewRaw(`SELECT organization_id FROM tenants WHERE id = ?`, tenantID).Scan(ctx, &orgID); err != nil {
		t.Fatal(err)
	}
	email := "blocker-" + strconv.FormatInt(time.Now().UnixNano(), 36) + "@example.com"
	user, err := tenancypg.New(database, rbacpg.New(database)).CreateUser(ctx, orgID, email)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	var spID string
	if err := database.NewRaw(`INSERT INTO service_principals (tenant_id, name, role_id)
VALUES (?, 'ci-bot', (SELECT id FROM roles WHERE tenant_id IS NULL LIMIT 1)) RETURNING id`, tenantID).Scan(ctx, &spID); err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	get := func(name, gate string) blockindex.Entry {
		t.Helper()
		page, err := store.List(ctx, tenantID, blockindex.Filter{Q: name, Gates: []string{gate}})
		if err != nil || len(page.Entries) != 1 {
			t.Fatalf("List %s/%s = %+v, %v", name, gate, page.Entries, err)
		}
		e, err := store.Get(ctx, tenantID, page.Entries[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		if e.BlockedByName != page.Entries[0].BlockedByName || e.ResolvedByName != page.Entries[0].ResolvedByName {
			t.Fatalf("Get and List disagree: %+v vs %+v", e, page.Entries[0])
		}
		return e
	}
	upsert := func(e blockindex.Event) {
		t.Helper()
		if err := store.Upsert(ctx, e, 1, at); err != nil {
			t.Fatal(err)
		}
	}

	manual := blockindex.Event{TenantID: tenantID, Ecosystem: "npm", Name: "manual", Version: "1.0.0", Gate: policy.GateGovernance, Decision: policy.Block, BlockedBy: user.ID}
	upsert(manual)
	upsert(blockindex.Event{TenantID: tenantID, Ecosystem: "npm", Name: "auto", Version: "1.0.0", Gate: policy.GateAdvisory, Decision: policy.Block})
	if e := get("manual", policy.GateGovernance); e.BlockedBy != user.ID || e.BlockedByName != email || e.ResolvedBy != "" || e.Resolution != "" {
		t.Fatalf("manual block = %+v, want blocked by %s", e, email)
	}
	if e := get("auto", policy.GateAdvisory); e.BlockedBy != "" || e.BlockedByName != "" {
		t.Fatalf("automated block = %+v, want no blocker", e)
	}

	// A person clears the block.
	if err := store.Resolve(ctx, tenantID, "npm", "manual", "", []string{policy.GateGovernance}, blockindex.Change{By: user.ID, Cause: blockindex.CauseBlockRemoved}); err != nil {
		t.Fatal(err)
	}
	if e := get("manual", policy.GateGovernance); e.Status != blockindex.StatusResolved || e.ResolvedBy != user.ID ||
		e.ResolvedByName != email || e.Resolution != blockindex.CauseBlockRemoved || e.BlockedByName != email {
		t.Fatalf("cleared block = %+v", e)
	}

	// A refusal makes it active again and forgets who resolved it.
	upsert(manual)
	if e := get("manual", policy.GateGovernance); e.Status != blockindex.StatusActive || e.ResolvedBy != "" || e.Resolution != "" {
		t.Fatalf("refused again = %+v, want active with no resolver", e)
	}

	// A service principal's exception, named within the tenant.
	if err := store.MarkExcepted(ctx, tenantID, "npm", "auto", "", []string{policy.GateAdvisory}, true,
		blockindex.Change{By: "service_principal:" + spID, Cause: blockindex.CauseException}); err != nil {
		t.Fatal(err)
	}
	if e := get("auto", policy.GateAdvisory); e.Status != blockindex.StatusExcepted || e.ResolvedByName != "ci-bot" || e.Resolution != blockindex.CauseException {
		t.Fatalf("excepted = %+v", e)
	}
	// A backlog flush keeps the exception and who set it.
	upsert(blockindex.Event{TenantID: tenantID, Ecosystem: "npm", Name: "auto", Version: "1.0.0", Gate: policy.GateAdvisory, Decision: policy.Block, Backlog: true})
	if e := get("auto", policy.GateAdvisory); e.Status != blockindex.StatusExcepted || e.ResolvedBy != "service_principal:"+spID {
		t.Fatalf("after backlog = %+v", e)
	}
	// Lifting the exception returns it to active with nobody recorded.
	if err := store.MarkExcepted(ctx, tenantID, "npm", "auto", "", []string{policy.GateAdvisory}, false, blockindex.Change{By: user.ID}); err != nil {
		t.Fatal(err)
	}
	e := get("auto", policy.GateAdvisory)
	if e.Status != blockindex.StatusActive || e.ResolvedBy != "" || e.Resolution != "" {
		t.Fatalf("exception lifted = %+v", e)
	}

	// The system's re-check names nobody; a token is kept but not named.
	resolved, err := store.SetStatus(ctx, tenantID, e.ID, blockindex.StatusResolved, blockindex.Change{Cause: blockindex.CauseRecheck})
	if err != nil || resolved.ResolvedBy != "" || resolved.Resolution != blockindex.CauseRecheck {
		t.Fatalf("system recheck = %+v, %v", resolved, err)
	}
	resolved, err = store.SetStatus(ctx, tenantID, e.ID, blockindex.StatusResolved, blockindex.Change{By: "token:tok1", Cause: blockindex.CauseRecheck})
	if err != nil || resolved.ResolvedBy != "token:tok1" || resolved.ResolvedByName != "" {
		t.Fatalf("token recheck = %+v, %v", resolved, err)
	}
	resolved, err = store.SetStatus(ctx, tenantID, e.ID, blockindex.StatusResolved, blockindex.Change{By: user.ID, Cause: blockindex.CauseRecheck})
	if err != nil || resolved.ResolvedByName != email {
		t.Fatalf("person recheck = %+v, %v", resolved, err)
	}
	active, err := store.SetStatus(ctx, tenantID, e.ID, blockindex.StatusActive, blockindex.Change{By: user.ID, Cause: blockindex.CauseRecheck})
	if err != nil || active.ResolvedBy != "" || active.Resolution != "" {
		t.Fatalf("back to active = %+v, %v", active, err)
	}

	// Release age passing is the system's.
	past := at.Add(-time.Hour)
	upsert(blockindex.Event{TenantID: tenantID, Ecosystem: "npm", Name: "young", Version: "1.0.0", Gate: policy.GateMinAge, Decision: policy.Block, AvailableAt: &past})
	if _, err := store.ResolveAged(ctx, at); err != nil {
		t.Fatal(err)
	}
	if e := get("young", policy.GateMinAge); e.Status != blockindex.StatusResolved || e.ResolvedBy != "" || e.Resolution != blockindex.CauseReleaseAge {
		t.Fatalf("aged = %+v", e)
	}
}
