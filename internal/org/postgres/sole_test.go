package postgres_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/db/migrationtest"
	"github.com/kurra-dev/kurra/internal/org"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
)

// Replicas starting together on an empty database create one organization,
// and every later call returns it.
func TestSoleOrganization_CreatesOneUnderConcurrency(t *testing.T) {
	database := migrationtest.ScratchDatabase(t)
	ctx := context.Background()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	store := orgpg.New(database)

	const callers = 8
	ids := make([]string, callers)
	errs := make([]error, callers)
	var wg sync.WaitGroup
	for i := range callers {
		wg.Go(func() {
			o, _, err := store.SoleOrganization(ctx, "Default")
			ids[i], errs[i] = o.ID, err
		})
	}
	wg.Wait()
	for i := range callers {
		if errs[i] != nil {
			t.Fatalf("caller %d: %v", i, errs[i])
		}
		if ids[i] != ids[0] {
			t.Fatalf("callers got different organizations: %v", ids)
		}
	}
	var count int
	if err := database.NewRaw(`SELECT count(*) FROM organizations`).Scan(ctx, &count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("organizations = %d, want 1", count)
	}

	got, _, err := store.SoleOrganization(ctx, "Other name")
	if err != nil || got.ID != ids[0] || got.Name != "Default" {
		t.Fatalf("later call = %+v, %v; want the existing Default", got, err)
	}
}

// More than one organization is refused, naming them oldest first.
func TestSoleOrganization_RefusesMoreThanOne(t *testing.T) {
	database := migrationtest.ScratchDatabase(t)
	ctx := context.Background()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	store := orgpg.New(database)
	first, err := store.CreateOrganization(ctx, "First")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateOrganization(ctx, "Second"); err != nil {
		t.Fatal(err)
	}

	_, found, err := store.SoleOrganization(ctx, "Default")
	if !errors.Is(err, org.ErrMultipleOrganizations) {
		t.Fatalf("err = %v, want ErrMultipleOrganizations", err)
	}
	if len(found) != 2 || found[0].ID != first.ID || found[1].Name != "Second" {
		t.Fatalf("found = %+v, want First then Second", found)
	}
}
