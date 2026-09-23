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
// internal/db/integration_test.go. There's no List method on Store to
// verify through (deferred — see internal/audit/audit.go's Store doc),
// so this queries the table directly instead.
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
