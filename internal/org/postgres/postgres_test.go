package postgres_test

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/org"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
)

// TestOrganizationCRUD exercises org.Store's full lifecycle — create, get and
// update — against a real PostgreSQL database. Skipped unless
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

	created, err := store.CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}

	renamed, err := store.UpdateOrganization(ctx, created.ID, "Acme Corp")
	if err != nil {
		t.Fatalf("UpdateOrganization: %v", err)
	}
	if renamed.Name != "Acme Corp" {
		t.Fatalf("UpdateOrganization: got %+v, want name %q", renamed, "Acme Corp")
	}

	const unknownID = "00000000-0000-0000-0000-000000000000"
	if _, err := store.GetOrganization(ctx, unknownID); !errors.Is(err, org.ErrNotFound) {
		t.Fatalf("GetOrganization (unknown): got %v, want org.ErrNotFound", err)
	}
	// An id that is not a UUID names no organization either.
	for _, malformed := range []string{"org1", "", "not-a-uuid"} {
		if _, err := store.GetOrganization(ctx, malformed); !errors.Is(err, org.ErrNotFound) {
			t.Fatalf("GetOrganization (%q): got %v, want org.ErrNotFound", malformed, err)
		}
	}
	if _, err := store.UpdateOrganization(ctx, unknownID, "New Name"); !errors.Is(err, org.ErrNotFound) {
		t.Fatalf("UpdateOrganization (unknown): got %v, want org.ErrNotFound", err)
	}
}
