package cache

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

func releasedAtFixture(t *testing.T, adapter *releaseTimeAdapter) (*Gateway, auth.Principal, registry.Artifact) {
	t.Helper()
	gw, principal, art := ageGateway(adapter.fakeAdapter, memstore.New())
	return gw, principal, art
}

func TestGatewayReleasedAt_ReadsThroughTheAdapterWithoutALicence(t *testing.T) {
	released := time.Date(2026, 9, 29, 19, 21, 12, 0, time.UTC)
	adapter := &releaseTimeAdapter{fakeAdapter: &fakeAdapter{name: "npm"}, version: "1.3.0", times: map[string]time.Time{"1.3.0": released}}
	gw, principal, art := releasedAtFixture(t, adapter)

	at, ok := gw.ReleasedAt(context.Background(), principal, art, adapter)
	if !ok || !at.Equal(released) {
		t.Fatalf("ReleasedAt = %v, %v; want %v", at, ok, released)
	}
	if gw.Age != nil {
		t.Fatal("the read must not depend on a policy checker")
	}
}

func TestGatewayReleasedAt_RemembersAnAnswer(t *testing.T) {
	adapter := &releaseTimeAdapter{fakeAdapter: &fakeAdapter{name: "npm"}, version: "1.3.0", times: map[string]time.Time{"1.3.0": time.Now().Add(-time.Hour)}}
	gw, principal, art := releasedAtFixture(t, adapter)
	for range 3 {
		if _, ok := gw.ReleasedAt(context.Background(), principal, art, adapter); !ok {
			t.Fatal("expected a time")
		}
	}
	if adapter.calls != 1 {
		t.Fatalf("upstream read %d times, want 1", adapter.calls)
	}
}

func TestGatewayReleasedAt_ScopedByTenant(t *testing.T) {
	adapter := &releaseTimeAdapter{fakeAdapter: &fakeAdapter{name: "npm"}, version: "1.3.0", times: map[string]time.Time{"1.3.0": time.Now()}}
	gw, principal, art := releasedAtFixture(t, adapter)
	gw.ReleasedAt(context.Background(), principal, art, adapter)
	other := principal
	other.TenantID = "t2"
	gw.ReleasedAt(context.Background(), other, art, adapter)
	if adapter.calls != 2 {
		t.Fatalf("another tenant must not reuse the answer: %d reads", adapter.calls)
	}
}

func TestGatewayReleasedAt_UnknownIsRememberedAndAFailureIsNot(t *testing.T) {
	unknown := &releaseTimeAdapter{fakeAdapter: &fakeAdapter{name: "npm"}, version: "1.3.0", times: map[string]time.Time{}}
	gw, principal, art := releasedAtFixture(t, unknown)
	for range 2 {
		if _, ok := gw.ReleasedAt(context.Background(), principal, art, unknown); ok {
			t.Fatal("an upstream with no time must report none")
		}
	}
	if unknown.calls != 1 {
		t.Fatalf("an unknown answer should be remembered: %d reads", unknown.calls)
	}

	failing := &releaseTimeAdapter{fakeAdapter: &fakeAdapter{name: "npm"}, version: "1.3.0", err: errors.New("upstream down")}
	gw, principal, art = releasedAtFixture(t, failing)
	for range 2 {
		gw.ReleasedAt(context.Background(), principal, art, failing)
	}
	if failing.calls != 2 {
		t.Fatalf("a failure must not be remembered: %d reads", failing.calls)
	}
}

func TestGatewayReleasedAt_NotCoveredOrNotAVersionedFile(t *testing.T) {
	plain := &fakeAdapter{name: "docker"}
	gw, principal, art := ageGateway(plain, memstore.New())
	if _, ok := gw.ReleasedAt(context.Background(), principal, art, plain); ok {
		t.Fatal("an adapter with no release times has no date")
	}
	notAFile := &releaseTimeAdapter{fakeAdapter: &fakeAdapter{name: "npm"}, version: ""}
	if _, ok := gw.ReleasedAt(context.Background(), principal, art, notAFile); ok || notAFile.calls != 0 {
		t.Fatal("a non-release file must not trigger a lookup")
	}
}

func TestGatewayExplainAge_WithoutAnExplainerThereIsNoPolicy(t *testing.T) {
	adapter := &releaseTimeAdapter{fakeAdapter: &fakeAdapter{name: "npm"}, version: "1.0.0"}
	gw, principal, art := releasedAtFixture(t, adapter)
	got, err := gw.ExplainAge(context.Background(), principal, art, adapter)
	if err != nil || got.State != AgeNoPolicy {
		t.Fatalf("got %+v, %v", got, err)
	}
	gw.Age = fakeAgeChecker{} // checks, but cannot explain
	if got, _ := gw.ExplainAge(context.Background(), principal, art, adapter); got.State != AgeNoPolicy {
		t.Fatalf("a checker that cannot explain reports no policy: %+v", got)
	}
}
