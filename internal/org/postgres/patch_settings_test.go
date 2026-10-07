package postgres_test

import (
	"context"
	"errors"
	"os"
	"reflect"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/org"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
)

// TestPatchSettings checks the merge semantics against a real database:
// keys present are set, removed keys go, absent keys are untouched, and
// concurrent patches of different keys both land. Skipped unless
// KURRA_TEST_DATABASE_URL is set.
func TestPatchSettings(t *testing.T) {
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

	created, err := store.CreateOrganization(ctx, "Patch Co")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	if err := store.SetSettings(ctx, created.ID, map[string]any{"a": "1", "b": "2", "c": "3"}); err != nil {
		t.Fatalf("SetSettings: %v", err)
	}

	got, err := store.PatchSettings(ctx, created.ID, map[string]any{"b": "20", "d": "4"}, []string{"c"})
	if err != nil {
		t.Fatalf("PatchSettings: %v", err)
	}
	want := map[string]any{"a": "1", "b": "20", "d": "4"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("PatchSettings returned %v, want %v", got, want)
	}
	stored, err := store.GetOrganization(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetOrganization: %v", err)
	}
	if !reflect.DeepEqual(stored.Settings, want) {
		t.Fatalf("stored settings = %v, want %v", stored.Settings, want)
	}

	var wg sync.WaitGroup
	for _, k := range []string{"x", "y", "z", "w"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := store.PatchSettings(ctx, created.ID, map[string]any{k: true}, nil); err != nil {
				t.Errorf("concurrent PatchSettings(%s): %v", k, err)
			}
		}()
	}
	wg.Wait()
	stored, _ = store.GetOrganization(ctx, created.ID)
	for _, k := range []string{"a", "b", "d", "x", "y", "z", "w"} {
		if _, ok := stored.Settings[k]; !ok {
			t.Errorf("key %q lost after concurrent patches: %v", k, stored.Settings)
		}
	}

	if err := store.DeleteOrganization(ctx, created.ID); err != nil {
		t.Fatalf("DeleteOrganization: %v", err)
	}
	if _, err := store.PatchSettings(ctx, created.ID, map[string]any{"a": 1}, nil); !errors.Is(err, org.ErrNotFound) {
		t.Fatalf("PatchSettings (deleted): got %v, want org.ErrNotFound", err)
	}
}
