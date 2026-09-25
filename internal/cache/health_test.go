package cache

import (
	"context"
	"testing"
)

// fakeHealthTracker is a trivial, named HealthTracker so
// SelectHealthTracker's dispatch tests can assert on identity (which
// instance got returned) without any real recording/summarizing logic.
type fakeHealthTracker struct {
	name string
}

func (f *fakeHealthTracker) RecordSuccess(context.Context, string) {}
func (f *fakeHealthTracker) RecordFailure(context.Context, string) {}
func (f *fakeHealthTracker) Status(context.Context, string) (HealthSummary, error) {
	return HealthSummary{}, nil
}

func TestGateway_SelectHealthTracker_FallsBackToLocalWhenUnentitled(t *testing.T) {
	local, distributed := &fakeHealthTracker{name: "local"}, &fakeHealthTracker{name: "distributed"}
	gw := &Gateway{Health: local, HealthDistributed: distributed, Entitlement: &fakeQuotaEntitlement{licensed: false}}

	got := gw.SelectHealthTracker(context.Background(), "org1")
	if got != local {
		t.Fatalf("SelectHealthTracker = %v, want the local tracker when unentitled", got)
	}
}

func TestGateway_SelectHealthTracker_UsesDistributedWhenEntitled(t *testing.T) {
	local, distributed := &fakeHealthTracker{name: "local"}, &fakeHealthTracker{name: "distributed"}
	gw := &Gateway{Health: local, HealthDistributed: distributed, Entitlement: &fakeQuotaEntitlement{licensed: true}}

	got := gw.SelectHealthTracker(context.Background(), "org1")
	if got != distributed {
		t.Fatalf("SelectHealthTracker = %v, want the distributed tracker when entitled", got)
	}
}

func TestGateway_SelectHealthTracker_NilEntitlementNeverUsesDistributed(t *testing.T) {
	local, distributed := &fakeHealthTracker{name: "local"}, &fakeHealthTracker{name: "distributed"}
	gw := &Gateway{Health: local, HealthDistributed: distributed} // Entitlement left nil

	got := gw.SelectHealthTracker(context.Background(), "org1")
	if got != local {
		t.Fatalf("SelectHealthTracker = %v, want the local tracker when Entitlement is nil, regardless of HealthDistributed", got)
	}
}

func TestGateway_SelectHealthTracker_EntitlementErrorFallsBackToLocal(t *testing.T) {
	local, distributed := &fakeHealthTracker{name: "local"}, &fakeHealthTracker{name: "distributed"}
	gw := &Gateway{Health: local, HealthDistributed: distributed, Entitlement: &fakeQuotaEntitlement{err: context.DeadlineExceeded}}

	got := gw.SelectHealthTracker(context.Background(), "org1")
	if got != local {
		t.Fatalf("SelectHealthTracker = %v, want the local tracker when the entitlement lookup errors", got)
	}
}

func TestGateway_SelectHealthTracker_NilHealthAndDistributed_ReturnsNil(t *testing.T) {
	gw := &Gateway{}
	if got := gw.SelectHealthTracker(context.Background(), "org1"); got != nil {
		t.Fatalf("SelectHealthTracker = %v, want nil when neither tracker is configured", got)
	}
}
