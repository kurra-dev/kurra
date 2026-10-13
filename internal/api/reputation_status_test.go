package api

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// Three independent "nothing was really evaluated" paths (no checker
// wired, org not licensed, a transient check error) must each report a
// distinct not_available/error status — never a silent "allow", which
// governanceStatus's own nil-Blocklist default already does and which
// this field deliberately does not copy.

func TestReputationForDetail_NoGatewayConfigured(t *testing.T) {
	got := reputationForDetail(context.Background(), Deps{}, auth.Principal{}, "pypi", "left-pad", "1.0.0", "left-pad-1.0.0.tar.gz")

	if got.Status != "not_available" {
		t.Fatalf("Status = %q, want %q", got.Status, "not_available")
	}
	if got.Decision != "" {
		t.Fatalf("Decision = %q, want empty — an unconfigured checker must never report a decision at all", got.Decision)
	}
}

func TestReputationForDetail_NoReputationCheckerWired(t *testing.T) {
	reg := registry.NewManager()
	gw := cache.New(reg, storagetest.Shared{Store: memstore.New()})
	// gw.Reputation left nil — enterprise build with no checker wired, or
	// OSS build.
	deps := Deps{Gateway: gw}

	got := reputationForDetail(context.Background(), deps, auth.Principal{}, "pypi", "left-pad", "1.0.0", "left-pad-1.0.0.tar.gz")

	if got.Status != "not_available" {
		t.Fatalf("Status = %q, want %q", got.Status, "not_available")
	}
	if got.Reason == "" {
		t.Fatal("Reason is empty, want a non-empty explanation")
	}
}

func TestReputationForDetail_NotLicensed(t *testing.T) {
	reg := registry.NewManager()
	gw := cache.New(reg, storagetest.Shared{Store: memstore.New()})
	gw.Reputation = fakeReputationChecker{verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"should never be reached"}}}
	deps := Deps{Gateway: gw, Entitlement: &fakeEntitlementChecker{}} // no features granted

	got := reputationForDetail(context.Background(), deps, auth.Principal{OrganizationID: "org1"}, "pypi", "left-pad", "1.0.0", "left-pad-1.0.0.tar.gz")

	if got.Status != "not_available" {
		t.Fatalf("Status = %q, want %q (body: %+v)", got.Status, "not_available", got)
	}
	if !strings.Contains(got.Reason, "licensed") {
		t.Fatalf("Reason = %q, want it to mention licensing", got.Reason)
	}
}

func TestReputationForDetail_EntitlementCheckErrors_DegradesField_NotWholeResponse(t *testing.T) {
	reg := registry.NewManager()
	gw := cache.New(reg, storagetest.Shared{Store: memstore.New()})
	gw.Reputation = fakeReputationChecker{verdict: policy.Verdict{Decision: policy.Allow}}
	deps := Deps{Gateway: gw, Entitlement: &fakeEntitlementChecker{err: errors.New("entitlement store unavailable")}}

	got := reputationForDetail(context.Background(), deps, auth.Principal{OrganizationID: "org1"}, "pypi", "left-pad", "1.0.0", "left-pad-1.0.0.tar.gz")

	if got.Status != "error" {
		t.Fatalf("Status = %q, want %q — an entitlement-lookup fault must degrade this field, not panic/500 the caller", got.Status, "error")
	}
}

// popularNamesFor is a reputation checker that has popular names for the
// ecosystems it lists, and answers with verdict for any name it is asked about.
type popularNamesFor struct {
	fakeReputationChecker
	ecosystems map[string]bool
}

func (p popularNamesFor) HasReputationData(ecosystem string) bool { return p.ecosystems[ecosystem] }

// An ecosystem the checker has no popular names for is reported as not judged,
// and the checker is not asked, since its Allow would say nothing about the name;
// an ecosystem it has names for is evaluated as before.
func TestReputationForDetail_NoPopularNamesForTheEcosystem(t *testing.T) {
	reg := registry.NewManager()
	gw := cache.New(reg, storagetest.Shared{Store: memstore.New()})
	gw.Reputation = popularNamesFor{
		fakeReputationChecker: fakeReputationChecker{verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"should never be reached"}}},
		ecosystems:            map[string]bool{"pypi": true},
	}
	deps := Deps{Gateway: gw, Entitlement: &fakeEntitlementChecker{features: map[entitlement.Feature]bool{entitlement.FeatureTyposquatDetection: true}}}
	principal := auth.Principal{OrganizationID: "org1"}

	got := reputationForDetail(context.Background(), deps, principal, "cargo", "serde", "1.0.0", "serde-1.0.0.crate")
	if got.Status != "no_data" || got.Decision != "" || got.Reason == "" {
		t.Fatalf("cargo: %+v, want status no_data with a reason and no decision", got)
	}

	got = reputationForDetail(context.Background(), deps, principal, "pypi", "left-pad", "1.0.0", "left-pad-1.0.0.tar.gz")
	if got.Status != "evaluated" || got.Decision != policy.Block.String() {
		t.Fatalf("pypi: %+v, want it evaluated as before", got)
	}
}

func TestReputationForDetail_CheckReputationErrors_DegradesGracefully(t *testing.T) {
	reg := registry.NewManager()
	gw := cache.New(reg, storagetest.Shared{Store: memstore.New()})
	gw.Reputation = fakeReputationChecker{err: errors.New("popularity index unavailable")}
	deps := Deps{Gateway: gw, Entitlement: &fakeEntitlementChecker{features: map[entitlement.Feature]bool{entitlement.FeatureTyposquatDetection: true}}}

	got := reputationForDetail(context.Background(), deps, auth.Principal{OrganizationID: "org1"}, "pypi", "left-pad", "1.0.0", "left-pad-1.0.0.tar.gz")

	// This is the deliberate asymmetry with checkReputationGate (which
	// fails secure and blocks the live fetch on the same kind of error):
	// a read-only status display must degrade the field, never fail the
	// whole artifactDetail response the way Governance's current
	// WriteInternalError-on-error handling does.
	if got.Status != "error" {
		t.Fatalf("Status = %q, want %q", got.Status, "error")
	}
	if got.Decision != "" {
		t.Fatalf("Decision = %q, want empty on error", got.Decision)
	}
}

func TestReputationForDetail_Evaluated_NoEntitlementCheckerWired(t *testing.T) {
	// deps.Entitlement == nil (e.g. entitlement.Static{} not wired into
	// Deps at all) must not block evaluation — mirrors how Governance
	// treats a nil Deps.Blocklist as "field defaults," except here the
	// default must be not_available, never allow, so this only exercises
	// the "entitlement check skipped, still evaluates" branch.
	reg := registry.NewManager()
	gw := cache.New(reg, storagetest.Shared{Store: memstore.New()})
	gw.Reputation = fakeReputationChecker{verdict: policy.Verdict{Decision: policy.Allow}}
	deps := Deps{Gateway: gw} // Entitlement left nil

	got := reputationForDetail(context.Background(), deps, auth.Principal{}, "pypi", "left-pad", "1.0.0", "left-pad-1.0.0.tar.gz")

	if got.Status != "evaluated" {
		t.Fatalf("Status = %q, want %q (body: %+v)", got.Status, "evaluated", got)
	}
	if got.Decision != "allow" {
		t.Fatalf("Decision = %q, want %q", got.Decision, "allow")
	}
}

func TestReputationForDetail_Evaluated_Allow_NoReasons(t *testing.T) {
	reg := registry.NewManager()
	gw := cache.New(reg, storagetest.Shared{Store: memstore.New()})
	gw.Reputation = fakeReputationChecker{verdict: policy.Verdict{Decision: policy.Allow}}
	deps := Deps{Gateway: gw, Entitlement: &fakeEntitlementChecker{features: map[entitlement.Feature]bool{entitlement.FeatureTyposquatDetection: true}}}

	got := reputationForDetail(context.Background(), deps, auth.Principal{OrganizationID: "org1"}, "pypi", "left-pad", "1.0.0", "left-pad-1.0.0.tar.gz")

	if got.Status != "evaluated" || got.Decision != "allow" {
		t.Fatalf("got %+v, want status=evaluated decision=allow", got)
	}
	if got.Source != "automated_detector" {
		t.Fatalf("Source = %q, want %q", got.Source, "automated_detector")
	}
	if len(got.Reasons) != 0 {
		t.Fatalf("Reasons = %v, want none for an allow verdict", got.Reasons)
	}
}

// TestReputationForDetail_RedactsRawDetectorReasons is the load-bearing
// security assertion of redactReputationReasons: enterprise/typosquat's raw,
// mechanism-revealing reason strings must never reach the API response
// verbatim — they're a detector-evasion oracle, not just implementation
// detail.
func TestReputationForDetail_RedactsRawDetectorReasons(t *testing.T) {
	rawReason := `2 edit(s) from popular package "left-pad" (Damerau-Levenshtein)`

	reg := registry.NewManager()
	gw := cache.New(reg, storagetest.Shared{Store: memstore.New()})
	gw.Reputation = fakeReputationChecker{verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{rawReason}}}
	deps := Deps{Gateway: gw, Entitlement: &fakeEntitlementChecker{features: map[entitlement.Feature]bool{entitlement.FeatureTyposquatDetection: true}}}

	got := reputationForDetail(context.Background(), deps, auth.Principal{OrganizationID: "org1"}, "pypi", "left-pad0", "1.0.0", "left-pad0-1.0.0.tar.gz")

	if got.Status != "evaluated" || got.Decision != "block" {
		t.Fatalf("got %+v, want status=evaluated decision=block", got)
	}
	if len(got.Reasons) == 0 {
		t.Fatal("Reasons is empty, want a redacted category reason for a block verdict")
	}
	for _, r := range got.Reasons {
		if strings.Contains(r, "Damerau-Levenshtein") || strings.Contains(r, "left-pad") || strings.Contains(r, "edit(s)") {
			t.Fatalf("Reasons = %v, want the raw detector string never passed through — this is the recon-surface leak redaction exists to prevent", got.Reasons)
		}
	}
}

func TestRedactReputationReasons(t *testing.T) {
	cases := []struct {
		name        string
		verdict     policy.Verdict
		wantEmpty   bool
		wantNoMatch []string // raw substrings that must never appear in the redacted output
	}{
		{
			name:      "allow has no reasons",
			verdict:   policy.Verdict{Decision: policy.Allow, Reasons: []string{"should be dropped anyway"}},
			wantEmpty: true,
		},
		{
			name:        "block redacts to a generic category",
			verdict:     policy.Verdict{Decision: policy.Block, Reasons: []string{`single-bit-flip variant of popular package "requests"`}},
			wantNoMatch: []string{"single-bit-flip", "requests"},
		},
		{
			name:        "warn redacts to a generic category",
			verdict:     policy.Verdict{Decision: policy.Warn, Reasons: []string{"differing character(s) are adjacent on a QWERTY keyboard"}},
			wantNoMatch: []string{"QWERTY", "keyboard"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := redactReputationReasons(tc.verdict)
			if tc.wantEmpty {
				if len(got) != 0 {
					t.Fatalf("got %v, want no reasons", got)
				}
				return
			}
			if len(got) == 0 {
				t.Fatal("got no reasons, want a redacted category reason")
			}
			for _, r := range got {
				for _, raw := range tc.wantNoMatch {
					if strings.Contains(r, raw) {
						t.Fatalf("redacted reason %q still contains raw detector detail %q", r, raw)
					}
				}
			}
		})
	}
}
