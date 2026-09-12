package postgres_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/org"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
)

// TestOrganizationCRUD exercises org.Store's full lifecycle — update,
// soft-delete, and the slug-reuse this plan's partial unique index
// exists for — against a real PostgreSQL database. Skipped unless
// KURRA_TEST_DATABASE_URL is set, same convention as
// internal/db/integration_test.go.
func TestOrganizationCRUD(t *testing.T) {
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

	store := orgpg.New(database)
	slug := uniqueSlug()

	created, err := store.CreateOrganization(ctx, "Acme", slug)
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}

	renamed, err := store.UpdateOrganization(ctx, created.ID, "Acme Corp")
	if err != nil {
		t.Fatalf("UpdateOrganization: %v", err)
	}
	if renamed.Name != "Acme Corp" || renamed.Slug != slug {
		t.Fatalf("UpdateOrganization: got %+v, want name %q, slug unchanged (%q)", renamed, "Acme Corp", slug)
	}

	if err := store.DeleteOrganization(ctx, created.ID); err != nil {
		t.Fatalf("DeleteOrganization: %v", err)
	}

	// Idempotent-per-not-found: deleting again reports ErrNotFound, same
	// as credential.Store.DeleteCredential's convention.
	if err := store.DeleteOrganization(ctx, created.ID); !errors.Is(err, org.ErrNotFound) {
		t.Fatalf("DeleteOrganization (already deleted): got %v, want org.ErrNotFound", err)
	}

	// A soft-deleted org looks exactly like one that never existed.
	if _, err := store.GetOrganization(ctx, created.ID); !errors.Is(err, org.ErrNotFound) {
		t.Fatalf("GetOrganization (deleted): got %v, want org.ErrNotFound", err)
	}
	if _, err := store.UpdateOrganization(ctx, created.ID, "New Name"); !errors.Is(err, org.ErrNotFound) {
		t.Fatalf("UpdateOrganization (deleted): got %v, want org.ErrNotFound", err)
	}

	// The freed slug is reusable — the partial unique index this
	// migration adds only applies to live rows.
	reborn, err := store.CreateOrganization(ctx, "Acme II", slug)
	if err != nil {
		t.Fatalf("CreateOrganization (slug reuse after delete): %v", err)
	}
	if reborn.Slug != slug {
		t.Fatalf("CreateOrganization (slug reuse): got slug %q, want %q", reborn.Slug, slug)
	}
}

func uniqueSlug() string {
	return "acme-org-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}
