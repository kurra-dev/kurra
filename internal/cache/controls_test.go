package cache

import (
	"slices"
	"testing"

	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/scan"
)

func TestActiveControls_NothingWiredMeansNothingActive(t *testing.T) {
	gw := New(registry.NewManager(), nil)
	for _, c := range gw.ActiveControls() {
		if c.Active {
			t.Errorf("%s is active on a bare gateway", c.Name)
		}
	}
	if got := gw.MissingControls(ControlBlocklist, ControlSettings); !slices.Equal(got, []Control{ControlBlocklist, ControlSettings}) {
		t.Fatalf("missing = %v", got)
	}
}

// Every control reports on the field that switches it on, and only on it.
func TestActiveControls_EachFieldSwitchesOnItsControl(t *testing.T) {
	cases := []struct {
		control Control
		wire    func(*Gateway)
	}{
		{ControlReputation, func(g *Gateway) { g.Reputation = fakeReputationChecker{} }},
		{ControlBlocklist, func(g *Gateway) { g.Blocklist = fakeBlocklistChecker{} }},
		{ControlMinAge, func(g *Gateway) { g.Age = fakeAgeChecker{} }},
		{ControlSettings, func(g *Gateway) { g.Settings = fakeSettingsResolver{} }},
		{ControlCatalog, func(g *Gateway) { g.Catalog = priorDigestCatalog{} }},
		{ControlRefusalIndex, func(g *Gateway) { g.Refusals = &recordedRefusals{} }},
		{ControlFetchLease, func(g *Gateway) { g.Leaser = newMemLeaser() }},
		{ControlUpstreamQuota, func(g *Gateway) { g.Quota = newMemQuota() }},
		{ControlScan, func(g *Gateway) {
			g.Scanner = fixedScanner{report: scan.Report{}}
			g.Policy = policy.SeverityThreshold{BlockSeverity: scan.SeverityHigh}
		}},
	}
	for _, tc := range cases {
		t.Run(string(tc.control), func(t *testing.T) {
			gw := New(registry.NewManager(), nil)
			tc.wire(gw)
			active := map[Control]bool{}
			for _, c := range gw.ActiveControls() {
				active[c.Name] = c.Active
			}
			if !active[tc.control] {
				t.Fatalf("%s is not active after wiring it", tc.control)
			}
			for name, on := range active {
				if on && name != tc.control {
					t.Errorf("wiring %s also switched on %s", tc.control, name)
				}
			}
		})
	}
}

// The scan gate needs both halves; one alone is not a control.
func TestActiveControls_ScanNeedsAScannerAndAPolicy(t *testing.T) {
	gw := New(registry.NewManager(), nil)
	gw.Scanner = fixedScanner{}
	if len(gw.MissingControls(ControlScan)) != 1 {
		t.Fatal("a scanner without a policy counted as the scan gate")
	}
}

// A nil pointer stored in an interface field compares non-nil, which is how a
// constructor that returns "no checker" as a typed nil would hide a missing
// control. It must count as not wired.
func TestActiveControls_ATypedNilIsNotWired(t *testing.T) {
	gw := New(registry.NewManager(), nil)
	var checker *CachedBlocklistChecker
	gw.Blocklist = checker
	if got := gw.MissingControls(ControlBlocklist); len(got) != 1 {
		t.Fatalf("a typed nil blocklist counted as wired: missing = %v", got)
	}
}
