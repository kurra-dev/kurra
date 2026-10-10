package cache

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/scan"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// resolvingRefusals records refusals and the resolutions asked for.
type resolvingRefusals struct {
	mu       sync.Mutex
	events   []blockindex.Event
	resolved [][]string
}

func (r *resolvingRefusals) Record(_ context.Context, e blockindex.Event) {
	r.mu.Lock()
	r.events = append(r.events, e)
	r.mu.Unlock()
}

func (r *resolvingRefusals) Resolve(_ context.Context, tenantID, ecosystem, name, version string, gates []string) {
	r.mu.Lock()
	r.resolved = append(r.resolved, append([]string{tenantID, ecosystem, name, version}, gates...))
	r.mu.Unlock()
}

// A file the scan gate refuses is indexed like any other refusal, so the
// blocked-packages view shows what the scan stopped and why.
func TestScanRefusal_IsIndexed(t *testing.T) {
	adapter := &fakeAdapter{name: "npm", body: "malicious-bytes"}
	gw := robustnessGateway(t, memstore.New(), adapter)
	gw.Scanner = fixedScanner{report: criticalReport}
	gw.Policy = policy.SeverityThreshold{BlockSeverity: scan.SeverityHigh}
	recorded := &resolvingRefusals{}
	gw.Refusals = recorded

	if err := fetchFor(gw, robustnessArtifact, adapter, FetchModeCacheFirst); err == nil {
		t.Fatal("the scan should have refused the file")
	}
	if len(recorded.events) != 1 {
		t.Fatalf("recorded %d refusals, want 1", len(recorded.events))
	}
	e := recorded.events[0]
	if e.Gate != policy.GateScan || e.TenantID != "t1" || e.Name != robustnessArtifact.Name || e.Decision != policy.Block || len(e.Reasons) == 0 {
		t.Fatalf("event = %+v", e)
	}
}

// When the same file later passes the scan, the stale entry is resolved.
func TestScanRefusal_IsResolvedWhenTheFilePassesLater(t *testing.T) {
	adapter := &fakeAdapter{name: "npm", body: "bytes"}
	gw := robustnessGateway(t, memstore.New(), adapter)
	gw.Scanner = fixedScanner{report: scan.Report{}}
	gw.Policy = policy.SeverityThreshold{BlockSeverity: scan.SeverityHigh}
	recorded := &resolvingRefusals{}
	gw.Refusals = recorded

	if err := fetchFor(gw, robustnessArtifact, adapter, FetchModeCacheFirst); err != nil {
		t.Fatal(err)
	}
	if len(recorded.resolved) != 1 || !slices.Contains(recorded.resolved[0], policy.GateScan) || recorded.resolved[0][2] != robustnessArtifact.Name {
		t.Fatalf("resolved = %v, want the scan entry for the file", recorded.resolved)
	}
}

// With no scanner configured nothing is resolved: there is no scan entry to clear.
func TestScanRefusal_NothingResolvedWithoutAScanner(t *testing.T) {
	adapter := &fakeAdapter{name: "npm", body: "bytes"}
	gw := robustnessGateway(t, memstore.New(), adapter)
	recorded := &resolvingRefusals{}
	gw.Refusals = recorded
	if err := fetchFor(gw, robustnessArtifact, adapter, FetchModeCacheFirst); err != nil {
		t.Fatal(err)
	}
	if len(recorded.resolved) != 0 {
		t.Fatalf("resolved = %v", recorded.resolved)
	}
}
