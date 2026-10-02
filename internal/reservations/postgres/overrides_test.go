package postgres_test

import (
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
	reservationspg "github.com/kurra-dev/kurra/internal/reservations/postgres"
)

func TestOverrides_SetGetRemoveList(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	store := reservationspg.NewOverrides(e.db)
	tenantID := e.tenant(t, e.organization(t))
	other := e.tenant(t, e.organization(t))

	first, err := store.Set(ctx, tenantID, registries.NPM, "Left-Pad", "user-1")
	if err != nil || first.Name != "left-pad" || first.OverrideBy != "user-1" || first.OverrideAt.IsZero() {
		t.Fatalf("Set = %+v, %v", first, err)
	}
	// Idempotent: the first setter stays on record.
	again, err := store.Set(ctx, tenantID, registries.NPM, "left-pad", "user-2")
	if err != nil || again.OverrideBy != "user-1" || !again.OverrideAt.Equal(first.OverrideAt) {
		t.Fatalf("second Set = %+v, %v", again, err)
	}
	if _, err := store.Set(ctx, tenantID, registries.NPM, "", "user-1"); !errors.Is(err, reservations.ErrInvalidName) {
		t.Fatalf("empty name: err = %v, want ErrInvalidName", err)
	}

	if _, ok, err := store.Get(ctx, tenantID, registries.NPM, "LEFT-PAD"); err != nil || !ok {
		t.Fatalf("Get = %v, %v", ok, err)
	}
	if _, ok, _ := store.Get(ctx, other, registries.NPM, "left-pad"); ok {
		t.Fatal("another tenant sees the override")
	}
	if _, ok, _ := store.Get(ctx, tenantID, registries.PyPI, "left-pad"); ok {
		t.Fatal("the override leaked into another ecosystem")
	}

	if _, err := store.Set(ctx, tenantID, registries.PyPI, "requests", "user-1"); err != nil {
		t.Fatal(err)
	}
	all, _ := store.List(ctx, tenantID, "")
	npmOnly, _ := store.List(ctx, tenantID, registries.NPM)
	if len(all) != 2 || len(npmOnly) != 1 {
		t.Fatalf("List = %d, npm only = %d", len(all), len(npmOnly))
	}
	if list, _ := store.List(ctx, other, ""); len(list) != 0 {
		t.Fatalf("another tenant lists %d overrides", len(list))
	}

	if _, err := store.Remove(ctx, other, registries.NPM, "left-pad"); !errors.Is(err, reservations.ErrNotFound) {
		t.Fatalf("another tenant's Remove: err = %v, want ErrNotFound", err)
	}
	if _, err := store.Remove(ctx, tenantID, registries.NPM, "left-pad"); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := store.Remove(ctx, tenantID, registries.NPM, "left-pad"); !errors.Is(err, reservations.ErrNotFound) {
		t.Fatalf("second Remove: err = %v, want ErrNotFound", err)
	}
}
