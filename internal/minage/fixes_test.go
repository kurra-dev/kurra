package minage

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/osv"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// fakeOSV answers FindAffecting from a map keyed "ecosystem|package"; every
// other Store method is left to the embedded nil interface.
type fakeOSV struct {
	osv.Store
	records map[string][]osv.AffectedRecord
	err     error
	asked   []string
}

func (f *fakeOSV) FindAffecting(_ context.Context, ecosystem, pkg string) ([]osv.AffectedRecord, error) {
	f.asked = append(f.asked, ecosystem+"|"+pkg)
	return f.records[ecosystem+"|"+pkg], f.err
}

func fixedIn(version string) []osv.AffectedRecord {
	return []osv.AffectedRecord{{
		VulnerabilityID: "GHSA-xxxx",
		Affected:        osv.Affected{Ranges: []osv.Range{{Type: "SEMVER", Events: []osv.Event{{Introduced: "0"}, {Fixed: version}}}}},
	}}
}

func TestOSVFixes(t *testing.T) {
	store := &fakeOSV{records: map[string][]osv.AffectedRecord{
		"cargo|serde":                   fixedIn("1.0.5"),
		"maven|org.example:lib":         fixedIn("2.3.1"),
		"nuget|newtonsoft.json":         fixedIn("13.0.1"),
		"go|github.com/Azure/azure-sdk": fixedIn("v1.2.3"),
		"pypi|requests":                 fixedIn("2.31.0"),
	}}
	// An advisory that has no fixed release yet.
	store.records["cargo|serde-with-an-open-advisory"] = []osv.AffectedRecord{
		{Affected: osv.Affected{Ranges: []osv.Range{{Type: "SEMVER", Events: []osv.Event{{Introduced: "0"}}}}}},
	}
	f := &OSVFixes{Store: store}

	cases := []struct {
		name string
		art  registry.Artifact
		want bool
	}{
		{"cargo fix", registry.Artifact{Ecosystem: "cargo", Name: "serde", Version: "1.0.5"}, true},
		{"cargo, not the fix", registry.Artifact{Ecosystem: "cargo", Name: "serde", Version: "1.0.6"}, false},
		{"maven fix", registry.Artifact{Ecosystem: "maven", Name: "org.example:lib", Version: "2.3.1"}, true},
		{"nuget fix", registry.Artifact{Ecosystem: "nuget", Name: "newtonsoft.json", Version: "13.0.1"}, true},
		{"go fix, escaped as the proxy spells it", registry.Artifact{Ecosystem: "go", Name: "github.com/!azure/azure-sdk", Version: "v1.2.3"}, true},
		{"go fix, in the module's own spelling", registry.Artifact{Ecosystem: "go", Name: "github.com/Azure/azure-sdk", Version: "v1.2.3"}, true},
		{"pypi fix from a download's path", registry.Artifact{Ecosystem: "pypi", Name: "requests", Path: "https/files.example.org/requests-2.31.0-py3-none-any.whl"}, true},
		{"pypi fix from a listing's file name", registry.Artifact{Ecosystem: "pypi", Name: "requests", Version: "requests-2.31.0.tar.gz"}, true},
		{"pypi, a different version", registry.Artifact{Ecosystem: "pypi", Name: "requests", Path: "requests-2.30.0.tar.gz"}, false},
		{"an advisory with no fix yet", registry.Artifact{Ecosystem: "cargo", Name: "serde-with-an-open-advisory", Version: "9.9.9"}, false},
		{"a package OSV has nothing for", registry.Artifact{Ecosystem: "cargo", Name: "unknown", Version: "1.0.0"}, false},
		{"npm has no OSV fix data here", registry.Artifact{Ecosystem: "npm", Name: "serde", Version: "1.0.5"}, false},
		{"composer has none either", registry.Artifact{Ecosystem: "composer", Name: "serde", Version: "1.0.5"}, false},
		{"no version", registry.Artifact{Ecosystem: "cargo", Name: "serde"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := f.FixesAdvisory(context.Background(), tc.art)
			if err != nil || got != tc.want {
				t.Fatalf("FixesAdvisory = %v, %v; want %v", got, err, tc.want)
			}
		})
	}

	t.Run("an ecosystem OSV does not cover is not even looked up", func(t *testing.T) {
		store.asked = nil
		_, _ = f.FixesAdvisory(context.Background(), registry.Artifact{Ecosystem: "npm", Name: "x", Version: "1.0.0"})
		if len(store.asked) != 0 {
			t.Fatalf("asked OSV about %v", store.asked)
		}
	})
	t.Run("go is looked up under its real module path", func(t *testing.T) {
		store.asked = nil
		_, _ = f.FixesAdvisory(context.Background(), registry.Artifact{Ecosystem: "go", Name: "github.com/!azure/azure-sdk", Version: "v1.2.3"})
		_, _ = f.FixesAdvisory(context.Background(), registry.Artifact{Ecosystem: "go", Name: "github.com/Azure/azure-sdk", Version: "v1.2.3"})
		if len(store.asked) != 2 || store.asked[0] != "go|github.com/Azure/azure-sdk" || store.asked[1] != "go|github.com/Azure/azure-sdk" {
			t.Fatalf("asked %v", store.asked)
		}
	})
}

func TestOSVFixes_StoreProblems(t *testing.T) {
	art := registry.Artifact{Ecosystem: "cargo", Name: "serde", Version: "1.0.5"}
	if fixes, err := (&OSVFixes{Store: &fakeOSV{err: errors.New("db down")}}).FixesAdvisory(context.Background(), art); fixes || err == nil {
		t.Fatalf("a failing store must surface: %v, %v", fixes, err)
	}
	if fixes, err := (&OSVFixes{}).FixesAdvisory(context.Background(), art); fixes || err != nil {
		t.Fatalf("no store means no fix, not an error: %v, %v", fixes, err)
	}
	var none *OSVFixes
	if fixes, err := none.FixesAdvisory(context.Background(), art); fixes || err != nil {
		t.Fatalf("a nil provider means no fix: %v, %v", fixes, err)
	}
}

// The whole chain: a version too new for the policy is let through when it is
// the release an advisory names as fixed, and only when the bypass is on.
func TestChecker_WithOSVFixes_TheBypassActuallyFires(t *testing.T) {
	fresh := testNow.Add(-time.Hour)
	art := registry.Artifact{Ecosystem: "cargo", Name: "serde", Version: "1.0.5", RegistryID: "r1"}
	build := func(settings map[string]any, records map[string][]osv.AffectedRecord) *Checker {
		c := newChecker(settings, nil)
		c.Fixes = &OSVFixes{Store: &fakeOSV{records: records}}
		return c
	}
	advisories := map[string][]osv.AffectedRecord{"cargo|serde": fixedIn("1.0.5")}
	bypass := map[string]any{tenancy.MinAgeDaysKey: 7.0, tenancy.MinAgeSecurityFixBypassKey: "auto"}
	timer := func() *fakeTimer {
		return &fakeTimer{version: "1.0.5", times: map[string]time.Time{"1.0.5": fresh}}
	}

	v, err := build(bypass, advisories).CheckAge(context.Background(), testPrincipal, art, timer())
	if err != nil || v.Blocked {
		t.Fatalf("a fix version with the bypass on must pass: %+v, %v", v, err)
	}
	v, _ = build(sevenDays, advisories).CheckAge(context.Background(), testPrincipal, art, timer())
	if !v.Blocked {
		t.Fatal("the same version must stay blocked with the bypass off")
	}
	v, _ = build(bypass, nil).CheckAge(context.Background(), testPrincipal, art, timer())
	if !v.Blocked {
		t.Fatal("a version no advisory names as fixed must stay blocked")
	}

	ex, err := build(bypass, advisories).ExplainAge(context.Background(), testPrincipal, art, timer())
	if err != nil || ex.Blocked || ex.Waived != "fixes a known advisory" {
		t.Fatalf("the detail screen must say it is waived: %+v, %v", ex, err)
	}
	rule, err := build(bypass, advisories).AgeRule(context.Background(), testPrincipal, art, timer())
	if err != nil || rule == nil {
		t.Fatal(err)
	}
	if rule.Refusal(context.Background(), "1.0.5", fresh) != "" {
		t.Fatal("the listing must not mark a fix version")
	}
	if rule.Refusal(context.Background(), "1.0.6", fresh) == "" {
		t.Fatal("the listing must still mark a fresh version that fixes nothing")
	}
}
