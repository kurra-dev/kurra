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

func TestCreateWithinLimit_CountsEachKindSeparately(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	a := e.tenant(t)

	if _, err := e.store.CreateWithinLimit(ctx, mirror(a, ecosystem.NPM, "one"), 2); err != nil {
		t.Fatalf("first: %v", err)
	}
	if _, err := e.store.CreateWithinLimit(ctx, mirror(a, ecosystem.PyPI, "two"), 2); err != nil {
		t.Fatalf("second: %v", err)
	}
	var le *planlimit.Error
	if _, err := e.store.CreateWithinLimit(ctx, mirror(a, ecosystem.Maven, "three"), 2); !errors.As(err, &le) || le.Limit != 2 || le.Used != 2 || le.Resource != planlimit.Upstreams {
		t.Fatalf("third: %v, want *planlimit.Error{upstreams, 2 of 2}", err)
	}

	// Hosted registries are counted on their own: full mirrors do not refuse
	// one, and the hosted ceiling refuses at its own limit across ecosystems.
	for i, eco := range []ecosystem.Ecosystem{ecosystem.NPM, ecosystem.PyPI, ecosystem.Cargo} {
		if _, err := e.store.CreateWithinLimit(ctx, hostedRegistry(a, eco, "hosted"), 3); err != nil {
			t.Fatalf("hosted %d at a full mirror limit: %v", i+1, err)
		}
	}
	if _, err := e.store.CreateWithinLimit(ctx, hostedRegistry(a, ecosystem.Maven, "hosted"), 3); !errors.As(err, &le) || le.Limit != 3 || le.Used != 3 || le.Resource != planlimit.HostedRegistries {
		t.Fatalf("fourth hosted: %v, want *planlimit.Error{hosted_registries, 3 of 3}", err)
	}
	if _, err := e.store.CreateWithinLimit(ctx, hostedRegistry(a, ecosystem.Maven, "unlimited"), 0); err != nil {
		t.Fatalf("hosted with no limit: %v", err)
	}

	// Another tenant has its own count.
	b := e.tenant(t)
	if _, err := e.store.CreateWithinLimit(ctx, mirror(b, ecosystem.NPM, "other"), 2); err != nil {
		t.Fatalf("other tenant mirror: %v", err)
	}
	if _, err := e.store.CreateWithinLimit(ctx, hostedRegistry(b, ecosystem.NPM, "other-hosted"), 3); err != nil {
		t.Fatalf("other tenant hosted: %v", err)
	}
}

func hostedRegistry(tenantID string, eco ecosystem.Ecosystem, slug string) registries.Registry {
	return registries.Registry{TenantID: tenantID, Ecosystem: eco, Kind: registries.KindHosted, Slug: slug, DisplayName: slug}
}

func TestRestoreWithinLimit_HostedKind(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	a := e.tenant(t)

	gone, err := e.store.Create(ctx, hostedRegistry(a, ecosystem.NPM, "gone"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Remove(ctx, a, gone.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Create(ctx, hostedRegistry(a, ecosystem.PyPI, "live")); err != nil {
		t.Fatal(err)
	}
	// A full mirror ceiling is not the hosted one.
	if _, err := e.store.Create(ctx, mirror(a, ecosystem.NPM, "mirror")); err != nil {
		t.Fatal(err)
	}

	var le *planlimit.Error
	if _, err := e.store.RestoreWithinLimit(ctx, a, gone.ID, time.Now(), 1); !errors.As(err, &le) || le.Resource != planlimit.HostedRegistries || le.Limit != 1 || le.Used != 1 {
		t.Fatalf("full: %v, want *planlimit.Error{hosted_registries, 1 of 1}", err)
	}
	if _, err := e.store.RestoreWithinLimit(ctx, a, gone.ID, time.Now(), 2); err != nil {
		t.Fatalf("with room: %v", err)
	}
}

func TestCreateWithinLimit_RemovedFreesSlot(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	a := e.tenant(t)

	first, err := e.store.CreateWithinLimit(ctx, mirror(a, ecosystem.NPM, "one"), 1)
	if err != nil {
		t.Fatal(err)
	}
	var le *planlimit.Error
	if _, err := e.store.CreateWithinLimit(ctx, mirror(a, ecosystem.PyPI, "two"), 1); !errors.As(err, &le) {
		t.Fatalf("full: %v, want *planlimit.Error", err)
	}
	if _, err := e.store.Remove(ctx, a, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.CreateWithinLimit(ctx, mirror(a, ecosystem.PyPI, "two"), 1); err != nil {
		t.Fatalf("after removal: %v", err)
	}
}

func TestCreateWithinLimit_ValidationAndConflictStillReported(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	a := e.tenant(t)

	if _, err := e.store.CreateWithinLimit(ctx, mirror(a, ecosystem.NPM, "dup"), 5); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.CreateWithinLimit(ctx, mirror(a, ecosystem.NPM, "dup"), 5); !errors.Is(err, registries.ErrConflict) {
		t.Fatalf("duplicate slug: %v, want ErrConflict", err)
	}
	bad := mirror(a, ecosystem.NPM, "nourl")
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
	for i, eco := range []ecosystem.Ecosystem{ecosystem.NPM, ecosystem.PyPI, ecosystem.Maven} {
		if _, err := e.store.Create(ctx, mirror(a, eco, "m"+string(rune('a'+i)))); err != nil {
			t.Fatal(err)
		}
	}
	var le *planlimit.Error
	if _, err := e.store.CreateWithinLimit(ctx, mirror(a, ecosystem.NuGet, "more"), 1); !errors.As(err, &le) || le.Used != 3 {
		t.Fatalf("seeded mirrors must count: %v", err)
	}
}

func TestRestoreWithinLimit_RefusedWhenFull(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	a := e.tenant(t)

	gone, err := e.store.Create(ctx, mirror(a, ecosystem.NPM, "gone"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Remove(ctx, a, gone.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Create(ctx, mirror(a, ecosystem.PyPI, "live")); err != nil {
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

	gone, err := e.store.Create(ctx, mirror(a, ecosystem.NPM, "gone"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Remove(ctx, a, gone.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Create(ctx, mirror(a, ecosystem.PyPI, "live")); err != nil {
		t.Fatal(err)
	}
	later := time.Now().AddDate(0, 0, registries.DefaultRetentionDays+1)
	if _, err := e.store.RestoreWithinLimit(ctx, a, gone.ID, later, 1); !errors.Is(err, registries.ErrRetentionExpired) {
		t.Fatalf("past retention while full: %v, want ErrRetentionExpired", err)
	}
	// An active registry is a state conflict whatever the limit.
	live, err := e.store.GetBySlug(ctx, a, ecosystem.PyPI, "live")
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
		gone, err := e.store.Create(ctx, mirror(a, ecosystem.NPM, "gone"))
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
			_, errs[0] = e.store.CreateWithinLimit(ctx, mirror(a, ecosystem.PyPI, "new"), 1)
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
