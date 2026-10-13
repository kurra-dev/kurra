//go:build enterprise

package main

import (
	"context"
	"testing"

	"github.com/kurra-dev/kurra/enterprise/artifactgovernance"
	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// versionMatchingStore finds an override the way the Postgres store does: the
// one for the artifact's exact version, else the one for the whole package.
type versionMatchingStore struct {
	fakeGovernanceStore
	overrides []artifactgovernance.Override
}

func (s *versionMatchingStore) GetOverride(_ context.Context, _ string, art registry.Artifact) (artifactgovernance.Override, bool, error) {
	var whole *artifactgovernance.Override
	for i, o := range s.overrides {
		if o.Ecosystem != art.Ecosystem || o.Name != art.Name {
			continue
		}
		if o.Version == "" {
			whole = &s.overrides[i]
		} else if o.Version == art.Version {
			return o, true, nil
		}
	}
	if whole != nil {
		return *whole, true, nil
	}
	return artifactgovernance.Override{}, false, nil
}

// Packages whose version is in no field of the request, only in the name of
// the file: version is the one an override names, files are of that version,
// other is of another.
var fileNamedVersions = []struct {
	ecosystem, name, version string
	files                    []string
	other                    string
}{
	{"npm", "left-pad", "1.3.0", []string{"left-pad-1.3.0.tgz"}, "left-pad-1.3.1.tgz"},
	{"pypi", "requests", "2.31.0", []string{"https/files.pythonhosted.org/packages/aa/requests-2.31.0-py3-none-any.whl", "requests-2.31.0.tar.gz"}, "requests-2.32.0.tar.gz"},
	{"rubygems", "nokogiri", "1.16.0", []string{"nokogiri-1.16.0.gem", "nokogiri-1.16.0-x86_64-linux.gem"}, "nokogiri-1.17.0.gem"},
}

func fileOf(ecosystem, name, path string) registry.Artifact {
	return registry.Artifact{Ecosystem: ecosystem, Name: name, Path: path}
}

// A manual block of one version refuses every file of it and leaves other
// versions to the automated checks.
func TestCompositeBlocklistChecker_VersionScopedBlock(t *testing.T) {
	for _, p := range fileNamedVersions {
		auto := &spyAutoChecker{verdict: policy.Verdict{Decision: policy.Allow}}
		store := &versionMatchingStore{overrides: []artifactgovernance.Override{
			{Ecosystem: p.ecosystem, Name: p.name, Version: p.version, Decision: policy.Block, Reason: "bad release"},
		}}
		checker := &compositeBlocklistChecker{manualStore: store, autos: []cache.BlocklistChecker{auto}}

		for _, path := range p.files {
			v, err := checker.Check(context.Background(), testPrincipal(), fileOf(p.ecosystem, p.name, path))
			if err != nil || v.Decision != policy.Block || v.Source != policy.SourceManual {
				t.Errorf("%s %s: %+v, %v; want a manual block", p.ecosystem, path, v, err)
			}
		}
		v, err := checker.Check(context.Background(), testPrincipal(), fileOf(p.ecosystem, p.name, p.other))
		if err != nil || v.Decision != policy.Allow || !auto.called {
			t.Errorf("%s %s: %+v, %v, automated checks consulted: %v; want the other version left to them", p.ecosystem, p.other, v, err, auto.called)
		}
	}
}

// A manual exception for one version waives its own gate for every file of it,
// and leaves another gate's refusal, and other versions, as they were.
func TestCompositeBlocklistChecker_VersionScopedException(t *testing.T) {
	for _, p := range fileNamedVersions {
		auto := &spyAutoChecker{verdict: policy.Verdict{Decision: policy.Block, Gates: []string{policy.GateAdvisory}, References: []string{"GHSA-1"}}}
		store := &versionMatchingStore{overrides: []artifactgovernance.Override{
			{Ecosystem: p.ecosystem, Name: p.name, Version: p.version, Decision: policy.Allow, Scope: policy.GateAdvisory, Reason: "false positive"},
		}}
		checker := &compositeBlocklistChecker{manualStore: store, autos: []cache.BlocklistChecker{auto}}

		for _, path := range p.files {
			v, err := checker.Check(context.Background(), testPrincipal(), fileOf(p.ecosystem, p.name, path))
			if err != nil || v.Decision != policy.Allow || v.Source != policy.SourceManual {
				t.Errorf("%s %s: %+v, %v; want the advisory refusal waived", p.ecosystem, path, v, err)
			}
		}
		if v, _ := checker.Check(context.Background(), testPrincipal(), fileOf(p.ecosystem, p.name, p.other)); v.Decision != policy.Block {
			t.Errorf("%s %s: %+v; the exception reached another version", p.ecosystem, p.other, v)
		}

		auto.verdict = policy.Verdict{Decision: policy.Block, Gates: []string{policy.GateLicense}}
		if v, _ := checker.Check(context.Background(), testPrincipal(), fileOf(p.ecosystem, p.name, p.files[0])); v.Decision != policy.Block {
			t.Errorf("%s %s: %+v; an advisory exception waived a license refusal", p.ecosystem, p.files[0], v)
		}
	}
}

// An index entry written before versions were recorded for these files has
// only a path; rechecking it must find the override for its version.
func TestCompositeBlocklistChecker_RecheckFindsTheVersionOfAnEntryWithOnlyAPath(t *testing.T) {
	for _, p := range fileNamedVersions {
		store := &versionMatchingStore{overrides: []artifactgovernance.Override{
			{Ecosystem: p.ecosystem, Name: p.name, Version: p.version, Decision: policy.Block},
		}}
		checker := &compositeBlocklistChecker{manualStore: store}
		entry := blockindex.Entry{TenantID: "t1", Ecosystem: p.ecosystem, Name: p.name, Path: p.files[0], Gate: policy.GateGovernance}

		if got, err := checker.Recheck(context.Background(), "org1", entry); err != nil || got != blockindex.StatusActive {
			t.Errorf("%s %s: recheck = %q, %v; want the manual block still active", p.ecosystem, p.files[0], got, err)
		}
		entry.Path = p.other
		if got, err := checker.Recheck(context.Background(), "org1", entry); err != nil || got != blockindex.StatusResolved {
			t.Errorf("%s %s: recheck = %q, %v; want another version resolved", p.ecosystem, p.other, got, err)
		}
	}
}
