package postgres_test

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/netallowlist"
	netallowlistpg "github.com/kurra-dev/kurra/internal/netallowlist/postgres"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// connectAndMigrate: KURRA_TEST_DATABASE_URL unset self-skips, matching
// every other internal/*/postgres package's Postgres-backed tests.
func connectAndMigrate(t *testing.T) (*netallowlistpg.Store, string) {
	t.Helper()
	_, store, orgID := connectDB(t)
	return store, orgID
}

func connectDB(t *testing.T) (*bun.DB, *netallowlistpg.Store, string) {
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

	orgStore := orgpg.New(database)
	organization, err := orgStore.CreateOrganization(ctx, "Acme "+uniqueSuffix(t))
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}

	return database, netallowlistpg.New(database), organization.ID
}

func TestStore_CreatorName_OrderAndRemove(t *testing.T) {
	database, store, orgID := connectDB(t)
	ctx := context.Background()

	suffix := uniqueSuffix(t)
	users := tenancypg.New(database, nil)
	plain, err := users.CreateUser(ctx, orgID, "plain-"+suffix+"@example.com")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	named, err := users.CreateUser(ctx, orgID, "named-"+suffix+"@example.com")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if _, err := database.ExecContext(ctx,
		`INSERT INTO github_identities (external_subject, tenancy_user_id, organization_id, name) VALUES (?, ?, ?, 'Ada Lovelace')`,
		"sub-"+suffix, named.ID, orgID); err != nil {
		t.Fatalf("insert identity: %v", err)
	}

	first, err := store.AddEntry(ctx, orgID, "10.1.0.0/16", "first", plain.ID)
	if err != nil {
		t.Fatalf("AddEntry: %v", err)
	}
	if first.CreatedByName != plain.Email {
		t.Fatalf("AddEntry CreatedByName = %q, want the email %q", first.CreatedByName, plain.Email)
	}
	if _, err := store.AddEntry(ctx, orgID, "10.2.0.0/16", "second", named.ID); err != nil {
		t.Fatalf("AddEntry: %v", err)
	}
	if _, err := store.AddEntry(ctx, orgID, "10.3.0.0/16", "third", ""); err != nil {
		t.Fatalf("AddEntry: %v", err)
	}

	entries, err := store.ListEntries(ctx, orgID)
	if err != nil {
		t.Fatalf("ListEntries: %v", err)
	}
	if len(entries) != 3 || entries[0].Prefix != "10.1.0.0/16" || entries[1].Prefix != "10.2.0.0/16" || entries[2].Prefix != "10.3.0.0/16" {
		t.Fatalf("order = %+v, want oldest first", entries)
	}
	if entries[1].CreatedByName != "Ada Lovelace" || entries[2].CreatedByName != "" {
		t.Fatalf("names = %q, %q, want the identity name and empty", entries[1].CreatedByName, entries[2].CreatedByName)
	}

	removed, err := store.RemoveEntry(ctx, orgID, entries[1].ID)
	if err != nil || removed.Prefix != "10.2.0.0/16" || removed.Description != "second" {
		t.Fatalf("RemoveEntry = %+v, %v, want the removed entry", removed, err)
	}
	if _, err := store.RemoveEntry(ctx, orgID, entries[1].ID); err != netallowlist.ErrNotFound {
		t.Fatalf("second RemoveEntry = %v, want ErrNotFound", err)
	}
}

func uniqueSuffix(t *testing.T) string {
	t.Helper()
	return strconv.FormatInt(time.Now().UnixNano(), 36)
}

// TestStore_AddEntry_NoAttributedUser covers the bootstrap-admin-token
// path: a caller with no attributed user (auth.Principal.UserID == "",
// see internal/auth/auth.go) must still be able to create an allowlist
// entry rather than fail on invalid uuid syntax for created_by.
func TestStore_AddEntry_NoAttributedUser(t *testing.T) {
	store, orgID := connectAndMigrate(t)
	ctx := context.Background()

	entry, err := store.AddEntry(ctx, orgID, "10.20.0.0/16", "self-hosted mirror", "")
	if err != nil {
		t.Fatalf("AddEntry with no attributed user: %v", err)
	}
	if entry.CreatedBy != "" {
		t.Fatalf("CreatedBy = %q, want empty", entry.CreatedBy)
	}

	entries, err := store.ListEntries(ctx, orgID)
	if err != nil {
		t.Fatalf("ListEntries: %v", err)
	}
	if len(entries) != 1 || entries[0].CreatedBy != "" {
		t.Fatalf("ListEntries = %+v, want one entry with empty CreatedBy", entries)
	}
}

func TestStore_AddEntry_DuplicatePrefix(t *testing.T) {
	store, orgID := connectAndMigrate(t)
	ctx := context.Background()

	if _, err := store.AddEntry(ctx, orgID, "10.30.0.0/16", "first", ""); err != nil {
		t.Fatalf("AddEntry: %v", err)
	}
	if _, err := store.AddEntry(ctx, orgID, "10.30.0.0/16", "duplicate", ""); err != netallowlist.ErrPrefixTaken {
		t.Fatalf("AddEntry duplicate: got %v, want ErrPrefixTaken", err)
	}
}
