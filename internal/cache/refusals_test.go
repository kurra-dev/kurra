package cache

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

type recordedRefusals struct{ events []blockindex.Event }

func (r *recordedRefusals) Record(_ context.Context, e blockindex.Event) {
	r.events = append(r.events, e)
}

// A refused first pull is indexed under each gate its verdict names, with
// the npm version recovered from the tarball path.
func TestGatewayFetch_RefusalIsRecorded(t *testing.T) {
	adapter := &fakeAdapter{name: "npm", body: "never-fetched"}
	gw := New(storagetest.Shared{Store: memstore.New()}, WithUpstreamRateLimit(0, 0))
	recorded := &recordedRefusals{}
	gw.Refusals = recorded
	gw.Blocklist = fakeBlocklistChecker{verdict: policy.Verdict{
		Decision:   policy.Block,
		Reasons:    []string{"critical advisory", "license denied"},
		Gates:      []string{policy.GateAdvisory, policy.GateLicense, policy.GateAdvisory},
		References: []string{"GHSA-1"},
	}}
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "bad-pkg", Path: "bad-pkg-2.0.0.tgz"}

	_, _, err := gw.FetchWithAdapter(context.Background(), principal, art, adapter)
	var blocked *ErrArtifactBlocked
	if !errors.As(err, &blocked) {
		t.Fatalf("Fetch err = %v, want ErrArtifactBlocked", err)
	}
	if len(recorded.events) != 2 {
		t.Fatalf("events = %+v, want one per distinct gate", recorded.events)
	}
	var gates []string
	for _, e := range recorded.events {
		gates = append(gates, e.Gate)
		if e.TenantID != "t1" || e.Version != "2.0.0" || e.Decision != policy.Block || e.References[0] != "GHSA-1" {
			t.Errorf("event = %+v", e)
		}
	}
	if !slices.Equal(gates, []string{policy.GateAdvisory, policy.GateLicense}) {
		t.Errorf("gates = %v", gates)
	}
}

// A verdict that names no gate is recorded under the call site's own gate.
func TestGatewayFetch_RefusalWithoutGatesUsesFallback(t *testing.T) {
	adapter := &fakeAdapter{name: "npm"}
	gw := New(storagetest.Shared{Store: memstore.New()}, WithUpstreamRateLimit(0, 0))
	recorded := &recordedRefusals{}
	gw.Refusals = recorded
	gw.Blocklist = fakeBlocklistChecker{verdict: policy.Verdict{Decision: policy.Block}}

	_, _, _ = gw.FetchWithAdapter(context.Background(), auth.Principal{TenantID: "t1"}, registry.Artifact{Ecosystem: "npm", Name: "p", Path: "p-1.0.0.tgz"}, adapter)
	if len(recorded.events) != 1 || recorded.events[0].Gate != policy.GateGovernance {
		t.Fatalf("events = %+v, want one governance refusal", recorded.events)
	}
}

// A manual block's refusal names the person who set it.
func TestGatewayFetch_RefusalNamesWhoBlocked(t *testing.T) {
	adapter := &fakeAdapter{name: "npm"}
	gw := New(storagetest.Shared{Store: memstore.New()}, WithUpstreamRateLimit(0, 0))
	recorded := &recordedRefusals{}
	gw.Refusals = recorded
	gw.Blocklist = fakeBlocklistChecker{verdict: policy.Verdict{Decision: policy.Block, Gates: []string{policy.GateGovernance}, DecidedBy: "u1"}}

	_, _, _ = gw.FetchWithAdapter(context.Background(), auth.Principal{TenantID: "t1"}, registry.Artifact{Ecosystem: "npm", Name: "p", Path: "p-1.0.0.tgz"}, adapter)
	if len(recorded.events) != 1 || recorded.events[0].BlockedBy != "u1" {
		t.Fatalf("events = %+v, want one refusal blocked by u1", recorded.events)
	}
}
