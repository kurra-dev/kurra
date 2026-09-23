package postgres_test

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	auditpg "github.com/kurra-dev/kurra/internal/audit/postgres"
	"github.com/kurra-dev/kurra/internal/db"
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

	events := []audit.Event{
		{TenantID: tenantID, Actor: "user-1", Action: "tenant.update", Artifact: "", Detail: "renamed"},
		{OrganizationID: orgID, Actor: "user-2", Action: "organization.delete"},
		{Actor: "system", Action: "license.verify", Detail: "license_id=abc"},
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
		Where("organization_id = ?", orgID).Where("action = ?", "organization.delete").
		ColumnExpr("count(*)").Scan(ctx, &orgCount); err != nil {
		t.Fatalf("count by organization_id: %v", err)
	}
	if orgCount != 1 {
		t.Fatalf("organization-scoped row count: got %d, want 1", orgCount)
	}

	var systemCount int
	if err := database.NewSelect().Table("audit_events").
		Where("tenant_id = ?", "").Where("organization_id = ?", "").Where("action = ?", "license.verify").
		ColumnExpr("count(*)").Scan(ctx, &systemCount); err != nil {
		t.Fatalf("count system-level row: %v", err)
	}
	if systemCount != 1 {
		t.Fatalf("system-level row count: got %d, want 1", systemCount)
	}
}

func uniqueID(prefix string) string {
	return prefix + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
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
