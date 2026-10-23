package postgres_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/planlimit"
	"github.com/kurra-dev/kurra/internal/registries"
)

func TestCreateWithinLimit_MirrorOnly(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	a := e.tenant(t)

	if _, err := e.store.CreateWithinLimit(ctx, mirror(a, registries.NPM, "one"), 2); err != nil {
		t.Fatalf("first: %v", err)
	}
	if _, err := e.store.CreateWithinLimit(ctx, mirror(a, registries.PyPI, "two"), 2); err != nil {
		t.Fatalf("second: %v", err)
	}
	var le *planlimit.Error
	if _, err := e.store.CreateWithinLimit(ctx, mirror(a, registries.Maven, "three"), 2); !errors.As(err, &le) || le.Limit != 2 || le.Used != 2 || le.Resource != planlimit.Upstreams {
		t.Fatalf("third: %v, want *planlimit.Error{upstreams, 2 of 2}", err)
	}

	// The ceiling is for mirrors: a hosted registry is not counted or refused.
	hosted := registries.Registry{TenantID: a, Ecosystem: registries.NPM, Kind: registries.KindHosted, Slug: "hosted", DisplayName: "hosted"}
	if _, err := e.store.CreateWithinLimit(ctx, hosted, 2); err != nil {
		t.Fatalf("hosted at a full mirror limit: %v", err)
	}

	// Another tenant has its own count.
	b := e.tenant(t)
	if _, err := e.store.CreateWithinLimit(ctx, mirror(b, registries.NPM, "other"), 2); err != nil {
		t.Fatalf("other tenant: %v", err)
	}
}

func TestCreateWithinLimit_RemovedFreesSlot(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	a := e.tenant(t)

	first, err := e.store.CreateWithinLimit(ctx, mirror(a, registries.NPM, "one"), 1)
	if err != nil {
		t.Fatal(err)
	}
	var le *planlimit.Error
	if _, err := e.store.CreateWithinLimit(ctx, mirror(a, registries.PyPI, "two"), 1); !errors.As(err, &le) {
		t.Fatalf("full: %v, want *planlimit.Error", err)
	}
	if _, err := e.store.Remove(ctx, a, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.CreateWithinLimit(ctx, mirror(a, registries.PyPI, "two"), 1); err != nil {
		t.Fatalf("after removal: %v", err)
	}
}

func TestCreateWithinLimit_ValidationAndConflictStillReported(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	a := e.tenant(t)

	if _, err := e.store.CreateWithinLimit(ctx, mirror(a, registries.NPM, "dup"), 5); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.CreateWithinLimit(ctx, mirror(a, registries.NPM, "dup"), 5); !errors.Is(err, registries.ErrConflict) {
		t.Fatalf("duplicate slug: %v, want ErrConflict", err)
	}
	bad := mirror(a, registries.NPM, "nourl")
	bad.UpstreamURL = ""
	if _, err := e.store.CreateWithinLimit(ctx, bad, 5); !errors.Is(err, registries.ErrInvalid) {
		t.Fatalf("mirror without url: %v, want ErrInvalid", err)
	}
}

// The seed set and Create apply no limit.
func TestCreateDoesNotCheckLimit(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	a := e.tenant(t)
	for i, eco := range []string{registries.NPM, registries.PyPI, registries.Maven} {
		if _, err := e.store.Create(ctx, mirror(a, ecosystem.Ecosystem(eco), "m"+string(rune('a'+i)))); err != nil {
			t.Fatal(err)
		}
	}
	var le *planlimit.Error
	if _, err := e.store.CreateWithinLimit(ctx, mirror(a, registries.NuGet, "more"), 1); !errors.As(err, &le) || le.Used != 3 {
		t.Fatalf("seeded mirrors must count: %v", err)
	}
}

func TestRestoreWithinLimit_RefusedWhenFull(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	a := e.tenant(t)

	gone, err := e.store.Create(ctx, mirror(a, registries.NPM, "gone"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Remove(ctx, a, gone.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Create(ctx, mirror(a, registries.PyPI, "live")); err != nil {
		t.Fatal(err)
	}

	var le *planlimit.Error
	if _, err := e.store.RestoreWithinLimit(ctx, a, gone.ID, time.Now(), 1); !errors.As(err, &le) || le.Limit != 1 || le.Used != 1 {
		t.Fatalf("full: %v, want *planlimit.Error 1 of 1", err)
	}
	if _, err := e.store.RestoreWithinLimit(ctx, a, gone.ID, time.Now(), 2); err != nil {
		t.Fatalf("with room: %v", err)
	}
}

// A restore past retention is reported as such even when the tenant is full.
func TestRestoreWithinLimit_RetentionBeforeLimit(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	a := e.tenant(t)

	gone, err := e.store.Create(ctx, mirror(a, registries.NPM, "gone"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Remove(ctx, a, gone.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Create(ctx, mirror(a, registries.PyPI, "live")); err != nil {
		t.Fatal(err)
	}
	later := time.Now().AddDate(0, 0, registries.DefaultRetentionDays+1)
	if _, err := e.store.RestoreWithinLimit(ctx, a, gone.ID, later, 1); !errors.Is(err, registries.ErrRetentionExpired) {
		t.Fatalf("past retention while full: %v, want ErrRetentionExpired", err)
	}
	// An active registry is a state conflict whatever the limit.
	live, err := e.store.GetBySlug(ctx, a, registries.PyPI, "live")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.RestoreWithinLimit(ctx, a, live.ID, time.Now(), 1); !errors.Is(err, registries.ErrState) {
		t.Fatalf("active: %v, want ErrState", err)
	}
}

// One slot, one create and one restore at once: exactly one wins.
func TestCreateAndRestoreMirrorRace(t *testing.T) {
	e := setup(t)
	e.db.SetMaxOpenConns(20)
	ctx := context.Background()

	for i := 0; i < 20; i++ {
		a := e.tenant(t)
		gone, err := e.store.Create(ctx, mirror(a, registries.NPM, "gone"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.store.Remove(ctx, a, gone.ID); err != nil {
			t.Fatal(err)
		}

		var wg sync.WaitGroup
		start := make(chan struct{})
		errs := make([]error, 2)
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, errs[0] = e.store.CreateWithinLimit(ctx, mirror(a, registries.PyPI, "new"), 1)
		}()
		go func() {
			defer wg.Done()
			<-start
			_, errs[1] = e.store.RestoreWithinLimit(ctx, a, gone.ID, time.Now(), 1)
		}()
		close(start)
		wg.Wait()

		won, full := 0, 0
		for _, err := range errs {
			var le *planlimit.Error
			switch {
			case err == nil:
				won++
			case errors.As(err, &le):
				full++
			default:
				t.Fatalf("iteration %d: %v", i, err)
			}
		}
		if won != 1 || full != 1 {
			t.Fatalf("iteration %d: %d won, %d refused (%v), want 1 and 1", i, won, full, errs)
		}
	}
}
