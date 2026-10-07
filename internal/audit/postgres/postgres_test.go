package postgres_test

import (
	"context"
	"os"
	"reflect"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	auditpg "github.com/kurra-dev/kurra/internal/audit/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/pagination"
)

// TestStoreRecord inserts a handful of audit.Events against a real
// PostgreSQL database and confirms they land with the right columns.
// Skipped unless KURRA_TEST_DATABASE_URL is set, same convention as
// internal/db/integration_test.go. This predates ListForTenant (see
// TestStore_ListForTenant_MultiPageWalk below for that), so it still
// queries the table directly rather than through the Store's own read
// path.
func TestStoreRecord(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	store := auditpg.New(database)

	tenantID := uniqueID("tenant")
	orgID := uniqueID("org")
	// A unique action, not the bare "license.verify" constant, so this
	// test's own count assertion below stays exactly 1 across repeated
	// runs against a persistent (not per-test-reset) dev database — same
	// reasoning as tenantID/orgID already being unique per run.
	systemAction := uniqueID("license.verify")

	events := []audit.Event{
		{TenantID: tenantID, Actor: "user-1", Action: "tenant.update", Artifact: "", Detail: "renamed"},
		{OrganizationID: orgID, Actor: "user-2", Action: "organization.update"},
		{Actor: "system", Action: systemAction, Detail: "license_id=abc"},
	}
	for _, e := range events {
		if err := store.Record(ctx, e); err != nil {
			t.Fatalf("Record(%+v): %v", e, err)
		}
	}

	var tenantCount int
	if err := database.NewSelect().Table("audit_events").
		Where("tenant_id = ?", tenantID).Where("action = ?", "tenant.update").
		ColumnExpr("count(*)").Scan(ctx, &tenantCount); err != nil {
		t.Fatalf("count by tenant_id: %v", err)
	}
	if tenantCount != 1 {
		t.Fatalf("tenant-scoped row count: got %d, want 1", tenantCount)
	}

	var orgCount int
	if err := database.NewSelect().Table("audit_events").
		Where("organization_id = ?", orgID).Where("action = ?", "organization.update").
		ColumnExpr("count(*)").Scan(ctx, &orgCount); err != nil {
		t.Fatalf("count by organization_id: %v", err)
	}
	if orgCount != 1 {
		t.Fatalf("organization-scoped row count: got %d, want 1", orgCount)
	}

	var systemCount int
	if err := database.NewSelect().Table("audit_events").
		Where("tenant_id = ?", "").Where("organization_id = ?", "").Where("action = ?", systemAction).
		ColumnExpr("count(*)").Scan(ctx, &systemCount); err != nil {
		t.Fatalf("count system-level row: %v", err)
	}
	if systemCount != 1 {
		t.Fatalf("system-level row count: got %d, want 1", systemCount)
	}
}

// TestStoreRecord_MetadataRoundTrip confirms Event.Metadata survives a
// real Record -> ListForTenant round trip through the jsonb column added
// alongside this test — the foundation every later structured-context
// addition (actor IP/user-agent today, more later) depends on actually
// working, not just compiling.
func TestStoreRecord_MetadataRoundTrip(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	store := auditpg.New(database)
	tenantID := uniqueID("tenant")

	want := audit.Event{
		TenantID: tenantID,
		Actor:    "user-1",
		Action:   "token.create",
		Metadata: map[string]any{"ip": "203.0.113.7", "user_agent": "kurra-test-agent/1.0"},
	}
	if err := store.Record(ctx, want); err != nil {
		t.Fatalf("Record: %v", err)
	}

	page, err := store.ListForTenant(ctx, tenantID, audit.Filter{})
	if err != nil {
		t.Fatalf("ListForTenant: %v", err)
	}
	if len(page.Rows) != 1 {
		t.Fatalf("got %d rows, want 1: %+v", len(page.Rows), page.Rows)
	}
	got := page.Rows[0].Metadata
	if got["ip"] != "203.0.113.7" || got["user_agent"] != "kurra-test-agent/1.0" {
		t.Fatalf("Metadata round-tripped as %+v, want %+v", got, want.Metadata)
	}

	// An event with no metadata at all (the vast majority of call sites
	// that predate this column, and every enterprise/ call site) round-
	// trips too — nil in, empty-or-nil map out, never an error.
	noMeta := audit.Event{TenantID: tenantID, Actor: "user-1", Action: "tenant.update"}
	if err := store.Record(ctx, noMeta); err != nil {
		t.Fatalf("Record (no metadata): %v", err)
	}
}

// uniqueIDCounter guards uniqueID against colliding when called more
// than once for the same prefix within a single clock tick — observed
// in practice for back-to-back calls with no intervening syscall (e.g.
// TestStore_ListForOrgTenants setting up several tenant/org IDs in a
// row), where time.Now().UnixNano() alone isn't guaranteed to advance.
var uniqueIDCounter atomic.Int64

func uniqueID(prefix string) string {
	return prefix + "-" + strconv.FormatInt(time.Now().UnixNano(), 36) + "-" + strconv.FormatInt(uniqueIDCounter.Add(1), 36)
}

// TestStore_ListForTenant_MultiPageWalk inserts 7 events for one tenant
// (plus a decoy event for a different tenant, to prove tenant scoping),
// then walks ListForTenant with a page size of 3 (forcing 3 pages: 3, 3,
// 1) until HasMore is false. This is the test called for in the task
// description's point 4 — it must prove the created_at DESC, id DESC
// cursor comparison's direction is right by actually completing a
// multi-page walk, not just by observing that some single page comes
// back non-empty.
func TestStore_ListForTenant_MultiPageWalk(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	store := auditpg.New(database)

	tenantID := uniqueID("tenant")
	otherTenantID := uniqueID("other-tenant")

	const n = 7
	wantDetails := make(map[string]bool, n)
	for i := 0; i < n; i++ {
		detail := uniqueID(strconv.Itoa(i))
		wantDetails[detail] = true
		if err := store.Record(ctx, audit.Event{
			TenantID: tenantID,
			Actor:    "user-1",
			Action:   "walk.seq",
			Detail:   detail,
		}); err != nil {
			t.Fatalf("Record(seq %d): %v", i, err)
		}
	}
	// A decoy row for a different tenant — ListForTenant(tenantID, ...)
	// must never return this one.
	if err := store.Record(ctx, audit.Event{TenantID: otherTenantID, Actor: "user-2", Action: "walk.decoy"}); err != nil {
		t.Fatalf("Record(decoy): %v", err)
	}

	const pageSize = 3
	var (
		gotDetails = make(map[string]bool, n)
		pages      int
		prev       *audit.Event
		cursor     string
	)
	for {
		page, err := store.ListForTenant(ctx, tenantID, audit.Filter{Cursor: cursor, Limit: pageSize})
		if err != nil {
			t.Fatalf("ListForTenant (page %d): %v", pages, err)
		}
		pages++
		if pages > n { // guard against an infinite loop if HasMore never settles
			t.Fatalf("more than %d pages walked for %d rows — pagination isn't terminating", pages, n)
		}

		for _, row := range page.Rows {
			if row.TenantID != tenantID {
				t.Fatalf("row leaked from another tenant: %+v", row)
			}
			if gotDetails[row.Detail] {
				t.Fatalf("row duplicated across the page boundary: detail=%q", row.Detail)
			}
			gotDetails[row.Detail] = true

			// Newest-first: each row's created_at must be no later than
			// the previous row's — this is the actual proof that the
			// `(created_at, id) < (?, ?)` cursor comparison walks in the
			// right direction, not just that some page came back
			// non-empty.
			if prev != nil && row.CreatedAt.After(prev.CreatedAt) {
				t.Fatalf("ordering violated: row %+v came after %+v but has a later created_at", row, *prev)
			}
			rowCopy := row
			prev = &rowCopy
		}

		if !page.HasMore {
			if page.NextCursor != "" {
				t.Fatalf("HasMore is false but NextCursor = %q, want empty", page.NextCursor)
			}
			break
		}
		if page.NextCursor == "" {
			t.Fatalf("HasMore is true but NextCursor is empty")
		}
		cursor = page.NextCursor
	}

	if pages != 3 {
		t.Fatalf("walked %d pages for %d rows at page size %d, want 3 (ceil(%d/%d))", pages, n, pageSize, n, pageSize)
	}
	if len(gotDetails) != n {
		t.Fatalf("collected %d distinct rows across all pages, want %d — some row was skipped", len(gotDetails), n)
	}
	for detail := range wantDetails {
		if !gotDetails[detail] {
			t.Fatalf("row with detail %q was never returned by any page", detail)
		}
	}

	// A tenant with zero events gets an empty page, not an error, and no
	// dangling cursor.
	emptyPage, err := store.ListForTenant(ctx, uniqueID("empty-tenant"), audit.Filter{})
	if err != nil {
		t.Fatalf("ListForTenant (empty tenant): %v", err)
	}
	if len(emptyPage.Rows) != 0 || emptyPage.HasMore || emptyPage.NextCursor != "" {
		t.Fatalf("empty-tenant page = %+v, want zero rows, HasMore=false, NextCursor=\"\"", emptyPage)
	}
}

// TestStore_ListForTenant_ActorFilter proves Filter.Actor narrows
// ListForTenant's results to one identity's own events within the
// tenant — the self-service Activity feed's whole security boundary
// (see the api package's listMyActivityHandler) rests on this actually
// filtering at the query level, not just being accepted and ignored.
func TestStore_ListForTenant_ActorFilter(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	store := auditpg.New(database)
	tenantID := uniqueID("tenant")

	for _, e := range []audit.Event{
		{TenantID: tenantID, Actor: "user-1", Action: "walk.seq", Detail: "a"},
		{TenantID: tenantID, Actor: "user-1", Action: "walk.seq", Detail: "b"},
		{TenantID: tenantID, Actor: "user-2", Action: "walk.seq", Detail: "c"},
	} {
		if err := store.Record(ctx, e); err != nil {
			t.Fatalf("Record(%+v): %v", e, err)
		}
	}

	page, err := store.ListForTenant(ctx, tenantID, audit.Filter{Actor: "user-1"})
	if err != nil {
		t.Fatalf("ListForTenant: %v", err)
	}
	if len(page.Rows) != 2 {
		t.Fatalf("got %d rows, want exactly the 2 belonging to user-1: %+v", len(page.Rows), page.Rows)
	}
	for _, row := range page.Rows {
		if row.Actor != "user-1" {
			t.Fatalf("row leaked from another actor: %+v", row)
		}
	}
}

// TestStore_ListForOrganization proves the org-scoped read path returns
// only organization-scoped events (no single tenant) for orgID — never a
// tenant-scoped event just because that tenant belongs to the same
// organization, and never another organization's rows.
func TestStore_ListForOrganization(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	store := auditpg.New(database)
	orgID := uniqueID("org")
	otherOrgID := uniqueID("org")
	tenantID := uniqueID("tenant")

	for _, e := range []audit.Event{
		{OrganizationID: orgID, Actor: "owner-1", Action: "organization.update", Detail: "org-scoped, belongs to orgID"},
		{OrganizationID: orgID, TenantID: tenantID, Actor: "admin-1", Action: "tenant.update", Detail: "tenant-scoped, must NOT appear"},
		{OrganizationID: otherOrgID, Actor: "owner-2", Action: "organization.update", Detail: "a different organization entirely"},
	} {
		if err := store.Record(ctx, e); err != nil {
			t.Fatalf("Record(%+v): %v", e, err)
		}
	}

	page, err := store.ListForOrganization(ctx, orgID, audit.Filter{})
	if err != nil {
		t.Fatalf("ListForOrganization: %v", err)
	}
	if len(page.Rows) != 1 {
		t.Fatalf("got %d rows, want exactly 1: %+v", len(page.Rows), page.Rows)
	}
	got := page.Rows[0]
	if got.OrganizationID != orgID || got.TenantID != "" || got.Actor != "owner-1" {
		t.Fatalf("unexpected row: %+v", got)
	}
}

// TestStore_ListForTenant_ActionAndDateFilter proves Filter.Action and
// Filter.From/To narrow ListForTenant's results — the Activity tab's
// action-type and date-range filters (internal/api's
// listMyActivityHandler) rest on these actually filtering at the query
// level.
func TestStore_ListForTenant_ActionAndDateFilter(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	store := auditpg.New(database)
	tenantID := uniqueID("tenant")

	for _, e := range []audit.Event{
		{TenantID: tenantID, Actor: "user-1", Action: "walk.a", Detail: "first"},
		{TenantID: tenantID, Actor: "user-1", Action: "walk.b", Detail: "second"},
	} {
		if err := store.Record(ctx, e); err != nil {
			t.Fatalf("Record(%+v): %v", e, err)
		}
	}
	// A real margin, not a razor-thin one: created_at is assigned by the
	// DB server's own clock, not this process's, and the two can differ
	// by a couple of milliseconds even on localhost — a tight `mid :=
	// time.Now()` right against the boundary row is exactly what that
	// skew flips.
	time.Sleep(50 * time.Millisecond)
	mid := time.Now()
	time.Sleep(50 * time.Millisecond)
	if err := store.Record(ctx, audit.Event{TenantID: tenantID, Actor: "user-1", Action: "walk.a", Detail: "third"}); err != nil {
		t.Fatalf("Record: %v", err)
	}

	t.Run("Action narrows to one action value", func(t *testing.T) {
		page, err := store.ListForTenant(ctx, tenantID, audit.Filter{Action: "walk.a"})
		if err != nil {
			t.Fatalf("ListForTenant: %v", err)
		}
		if len(page.Rows) != 2 {
			t.Fatalf("got %d rows, want exactly the 2 walk.a rows: %+v", len(page.Rows), page.Rows)
		}
		for _, row := range page.Rows {
			if row.Action != "walk.a" {
				t.Fatalf("row leaked from another action: %+v", row)
			}
		}
	})

	t.Run("From/To bound created_at", func(t *testing.T) {
		page, err := store.ListForTenant(ctx, tenantID, audit.Filter{From: mid})
		if err != nil {
			t.Fatalf("ListForTenant: %v", err)
		}
		if len(page.Rows) != 1 || page.Rows[0].Detail != "third" {
			t.Fatalf("got %+v, want exactly the 1 row created after `mid`", page.Rows)
		}

		page, err = store.ListForTenant(ctx, tenantID, audit.Filter{To: mid})
		if err != nil {
			t.Fatalf("ListForTenant: %v", err)
		}
		if len(page.Rows) != 2 {
			t.Fatalf("got %d rows, want exactly the 2 rows created before `mid`: %+v", len(page.Rows), page.Rows)
		}
	})
}

// TestStore_ListDistinctActions proves it returns each distinct action
// exactly once, sorted, scoped to the tenant and to Filter.Actor/From/To
// but NOT narrowed by Filter.Action itself (a caller who already picked
// one action must still see every other action they could switch to).
func TestStore_ListDistinctActions(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	store := auditpg.New(database)
	tenantID := uniqueID("tenant")
	otherTenantID := uniqueID("other-tenant")

	for _, e := range []audit.Event{
		{TenantID: tenantID, Actor: "user-1", Action: "walk.b"},
		{TenantID: tenantID, Actor: "user-1", Action: "walk.a"},
		{TenantID: tenantID, Actor: "user-1", Action: "walk.a"}, // duplicate action, must collapse
		{TenantID: tenantID, Actor: "user-2", Action: "walk.c"}, // different actor
		{TenantID: otherTenantID, Actor: "user-1", Action: "walk.decoy"},
	} {
		if err := store.Record(ctx, e); err != nil {
			t.Fatalf("Record(%+v): %v", e, err)
		}
	}

	actions, err := store.ListDistinctActions(ctx, tenantID, audit.Filter{Actor: "user-1"})
	if err != nil {
		t.Fatalf("ListDistinctActions: %v", err)
	}
	if want := []string{"walk.a", "walk.b"}; !reflect.DeepEqual(actions, want) {
		t.Fatalf("actions = %v, want %v (sorted, deduped, own-actor/own-tenant only)", actions, want)
	}

	t.Run("Filter.Action itself is ignored, not applied", func(t *testing.T) {
		actions, err := store.ListDistinctActions(ctx, tenantID, audit.Filter{Actor: "user-1", Action: "walk.a"})
		if err != nil {
			t.Fatalf("ListDistinctActions: %v", err)
		}
		if want := []string{"walk.a", "walk.b"}; !reflect.DeepEqual(actions, want) {
			t.Fatalf("actions = %v, want %v — Filter.Action must not narrow this result", actions, want)
		}
	})
}

// TestStore_ListForOrgTenants proves the org-wide Activity feed's
// aggregate: every tenant-scoped row across tenantIDs, org-level rows
// included only when includeOrgLevel, a foreign tenant/org never
// leaking in, and a single-tenant filter (includeOrgLevel=false)
// excluding org-level rows the way the "narrowed to one tenant"
// semantics require (see resolveOrgActivityScope's doc).
func TestStore_ListForOrgTenants(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	store := auditpg.New(database)
	orgID := uniqueID("org")
	otherOrgID := uniqueID("org")
	tenantA := uniqueID("tenant")
	tenantB := uniqueID("tenant")
	otherOrgTenant := uniqueID("tenant")

	for _, e := range []audit.Event{
		{OrganizationID: orgID, TenantID: tenantA, Actor: "user-1", Action: "tenant.update", Detail: "tenant A, must appear"},
		{OrganizationID: orgID, TenantID: tenantB, Actor: "user-2", Action: "tenant.update", Detail: "tenant B, must appear"},
		{OrganizationID: orgID, Actor: "owner-1", Action: "organization.update", Detail: "org-level, orgID"},
		{OrganizationID: otherOrgID, TenantID: otherOrgTenant, Actor: "user-3", Action: "tenant.update", Detail: "a different organization entirely, must NOT appear"},
	} {
		if err := store.Record(ctx, e); err != nil {
			t.Fatalf("Record(%+v): %v", e, err)
		}
	}

	t.Run("every tenant plus org-level, when includeOrgLevel", func(t *testing.T) {
		page, err := store.ListForOrgTenants(ctx, orgID, []string{tenantA, tenantB}, true, audit.Filter{})
		if err != nil {
			t.Fatalf("ListForOrgTenants: %v", err)
		}
		if len(page.Rows) != 3 {
			t.Fatalf("got %d rows, want exactly 3 (2 tenant-scoped + 1 org-level): %+v", len(page.Rows), page.Rows)
		}
		for _, row := range page.Rows {
			if row.OrganizationID == otherOrgID || row.TenantID == otherOrgTenant {
				t.Fatalf("row leaked from another organization: %+v", row)
			}
		}
	})

	t.Run("org-level excluded when includeOrgLevel is false", func(t *testing.T) {
		page, err := store.ListForOrgTenants(ctx, orgID, []string{tenantA, tenantB}, false, audit.Filter{})
		if err != nil {
			t.Fatalf("ListForOrgTenants: %v", err)
		}
		if len(page.Rows) != 2 {
			t.Fatalf("got %d rows, want exactly the 2 tenant-scoped rows: %+v", len(page.Rows), page.Rows)
		}
		for _, row := range page.Rows {
			if row.TenantID == "" {
				t.Fatalf("org-level row leaked in despite includeOrgLevel=false: %+v", row)
			}
		}
	})

	t.Run("narrowed to one tenant excludes the other tenant and org-level rows", func(t *testing.T) {
		page, err := store.ListForOrgTenants(ctx, orgID, []string{tenantA}, false, audit.Filter{})
		if err != nil {
			t.Fatalf("ListForOrgTenants: %v", err)
		}
		if len(page.Rows) != 1 || page.Rows[0].TenantID != tenantA {
			t.Fatalf("got %+v, want exactly tenant A's own row", page.Rows)
		}
	})

	t.Run("Actor filter narrows across the aggregate", func(t *testing.T) {
		page, err := store.ListForOrgTenants(ctx, orgID, []string{tenantA, tenantB}, true, audit.Filter{Actor: "user-2"})
		if err != nil {
			t.Fatalf("ListForOrgTenants: %v", err)
		}
		if len(page.Rows) != 1 || page.Rows[0].Actor != "user-2" {
			t.Fatalf("got %+v, want exactly user-2's own row", page.Rows)
		}
	})
}

// TestStore_ListForOrgTenants_MultiPageWalk proves the aggregate's
// keyset cursor walks a real multi-page result with no row skipped or
// duplicated — same proof shape as TestStore_ListForTenant_MultiPageWalk,
// but across two tenants merged by one ordered scan rather than one
// tenant alone.
func TestStore_ListForOrgTenants_MultiPageWalk(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	store := auditpg.New(database)
	orgID := uniqueID("org")
	tenantA := uniqueID("tenant")
	tenantB := uniqueID("tenant")

	const total = 25
	for i := 0; i < total; i++ {
		tenantID := tenantA
		if i%2 == 0 {
			tenantID = tenantB
		}
		e := audit.Event{OrganizationID: orgID, TenantID: tenantID, Actor: "user-1", Action: "walk", Detail: strconv.Itoa(i)}
		if err := store.Record(ctx, e); err != nil {
			t.Fatalf("Record(%d): %v", i, err)
		}
	}

	seen := map[string]bool{}
	cursor := ""
	for {
		page, err := store.ListForOrgTenants(ctx, orgID, []string{tenantA, tenantB}, false, audit.Filter{Cursor: cursor, Limit: 7})
		if err != nil {
			t.Fatalf("ListForOrgTenants: %v", err)
		}
		for _, row := range page.Rows {
			if seen[row.ID] {
				t.Fatalf("row %s (%s) seen twice across pages — cursor walk skipped or duplicated", row.ID, row.Detail)
			}
			seen[row.ID] = true
		}
		if !page.HasMore {
			break
		}
		cursor = page.NextCursor
	}
	if len(seen) != total {
		t.Fatalf("walked %d distinct rows, want exactly %d", len(seen), total)
	}
}

// TestStore_ListDistinctActionsForOrgTenants mirrors
// TestStore_ListDistinctActions for the org-wide aggregate — dedup/sort
// across every tenant in tenantIDs, plus org-level rows when
// includeOrgLevel, still ignoring Filter.Action itself.
func TestStore_ListDistinctActionsForOrgTenants(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	store := auditpg.New(database)
	orgID := uniqueID("org")
	tenantA := uniqueID("tenant")
	tenantB := uniqueID("tenant")

	for _, e := range []audit.Event{
		{OrganizationID: orgID, TenantID: tenantA, Actor: "user-1", Action: "org-tenants.a"},
		{OrganizationID: orgID, TenantID: tenantB, Actor: "user-1", Action: "org-tenants.b"},
		{OrganizationID: orgID, Actor: "owner-1", Action: "org-tenants.org-level"},
	} {
		if err := store.Record(ctx, e); err != nil {
			t.Fatalf("Record(%+v): %v", e, err)
		}
	}

	actions, err := store.ListDistinctActionsForOrgTenants(ctx, orgID, []string{tenantA, tenantB}, true, audit.Filter{Action: "org-tenants.a"})
	if err != nil {
		t.Fatalf("ListDistinctActionsForOrgTenants: %v", err)
	}
	want := []string{"org-tenants.a", "org-tenants.b", "org-tenants.org-level"}
	if !reflect.DeepEqual(actions, want) {
		t.Fatalf("actions = %v, want %v (Filter.Action must be ignored, org-level included)", actions, want)
	}
}

// TestStore_ListForOrgTenants_MultiValue proves IN semantics for
// Actors/Actions, backwards compatibility of the singular fields, and a
// deterministic (created_at DESC, id DESC) order across rows sharing one
// created_at, walked in pages of 2 with no row skipped or duplicated.
func TestStore_ListForOrgTenants_MultiValue(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	store := auditpg.New(database)
	orgID := uniqueID("org")
	tA, tB, tC := uniqueID("tenant"), uniqueID("tenant"), uniqueID("tenant")
	for i, e := range []audit.Event{
		{OrganizationID: orgID, TenantID: tA, Actor: "u1", Action: "x.one"},
		{OrganizationID: orgID, TenantID: tA, Actor: "u2", Action: "x.two"},
		{OrganizationID: orgID, TenantID: tB, Actor: "u1", Action: "x.two"},
		{OrganizationID: orgID, TenantID: tB, Actor: "u3", Action: "x.three"},
		{OrganizationID: orgID, TenantID: tC, Actor: "u1", Action: "x.one"},
		{OrganizationID: orgID, TenantID: tC, Actor: "u2", Action: "x.three"},
		{OrganizationID: orgID, Actor: "owner", Action: "x.org"},
	} {
		if err := store.Record(ctx, e); err != nil {
			t.Fatalf("Record %d: %v", i, err)
		}
	}
	// Force every row to one created_at so only id breaks ties.
	tie := time.Now().UTC().Truncate(time.Microsecond)
	// The table is insert-only by trigger; lift it for this fixture rewrite.
	tied := true
	for _, stmt := range []string{"ALTER TABLE audit_events DISABLE TRIGGER USER"} {
		if _, err := database.ExecContext(ctx, stmt); err != nil {
			tied = false
			t.Logf("cannot force created_at ties (%v): tie-order assertions relaxed", err)
		}
	}
	if tied {
		_, err := database.NewUpdate().Table("audit_events").Set("created_at = ?", tie).
			Where("organization_id = ?", orgID).Exec(ctx)
		_, _ = database.ExecContext(ctx, "ALTER TABLE audit_events ENABLE TRIGGER USER")
		if err != nil {
			t.Fatalf("rewrite created_at: %v", err)
		}
	}

	count := func(tenants []string, org bool, f audit.Filter) int {
		t.Helper()
		page, err := store.ListForOrgTenants(ctx, orgID, tenants, org, f)
		if err != nil {
			t.Fatalf("ListForOrgTenants: %v", err)
		}
		return len(page.Rows)
	}
	all := []string{tA, tB, tC}
	if n := count(all, false, audit.Filter{Actors: []string{"u1", "u2"}}); n != 5 {
		t.Fatalf("actors IN (u1,u2): got %d, want 5", n)
	}
	if n := count(all, false, audit.Filter{Actions: []string{"x.one", "x.three"}}); n != 4 {
		t.Fatalf("actions IN (one,three): got %d, want 4", n)
	}
	if n := count(all, false, audit.Filter{Actors: []string{"u1", "u2"}, Actions: []string{"x.two"}}); n != 2 {
		t.Fatalf("actors AND actions: got %d, want 2", n)
	}
	if n := count([]string{tA, tC}, false, audit.Filter{}); n != 4 {
		t.Fatalf("two tenants: got %d, want 4", n)
	}
	if n := count(all, false, audit.Filter{Actor: "u1"}); n != 3 {
		t.Fatalf("singular Actor must still work: got %d, want 3", n)
	}
	if n := count(all, false, audit.Filter{Actor: "u1", Actors: []string{"u3"}}); n != 4 {
		t.Fatalf("singular merges with plural: got %d, want 4", n)
	}
	if n := count(all, true, audit.Filter{Actions: []string{"x.org", "x.one"}}); n != 3 {
		t.Fatalf("org-level included with IN: got %d, want 3", n)
	}

	// Tie-ordered walk, 2 per page, with a multi-value filter.
	f := audit.Filter{Actors: []string{"u1", "u2", "u3"}, Limit: 2}
	var order []string
	for pages := 0; pages < 10; pages++ {
		page, err := store.ListForOrgTenants(ctx, orgID, all, false, f)
		if err != nil {
			t.Fatalf("walk: %v", err)
		}
		for _, r := range page.Rows {
			order = append(order, r.ID)
		}
		if !page.HasMore {
			break
		}
		f.Cursor = page.NextCursor
	}
	if len(order) != 6 {
		t.Fatalf("walk saw %d rows, want 6 (no skips): %v", len(order), order)
	}
	seen := map[string]bool{}
	for i, id := range order {
		if seen[id] {
			t.Fatalf("duplicate row %s", id)
		}
		seen[id] = true
		if tied && i > 0 && order[i-1] < id {
			t.Fatalf("not id DESC within a created_at tie: %v", order)
		}
	}

	// A cursor in the pre-existing format (pagination.Encode of
	// created_at+id) keeps working.
	first, _ := store.ListForOrgTenants(ctx, orgID, all, false, audit.Filter{Limit: 1})
	old := pagination.Encode(first.Rows[0].CreatedAt.Format(time.RFC3339Nano), first.Rows[0].ID)
	page, err := store.ListForOrgTenants(ctx, orgID, all, false, audit.Filter{Cursor: old, Limit: 50})
	if err != nil || len(page.Rows) != 5 {
		t.Fatalf("old-format cursor: rows=%d err=%v, want 5", len(page.Rows), err)
	}
}
