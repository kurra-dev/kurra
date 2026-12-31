package artifactgovernance

import (
	"context"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// versionedPackage is a package whose version lives only in the names of its
// files, with the files that belong to version and one that does not.
type versionedPackage struct {
	ecosystem, name, version string
	files                    []string // paths of files of version
	otherVersionFile         string   // a file of another version
}

var versionedPackages = []versionedPackage{
	{
		ecosystem: "npm", name: "left-pad", version: "1.3.0",
		files:            []string{"left-pad-1.3.0.tgz"},
		otherVersionFile: "left-pad-1.3.1.tgz",
	},
	{
		ecosystem: "npm", name: "@babel/core", version: "7.24.0",
		files:            []string{"core-7.24.0.tgz"},
		otherVersionFile: "core-7.25.0.tgz",
	},
	{
		ecosystem: "pypi", name: "requests", version: "2.31.0",
		files: []string{
			"https/files.pythonhosted.org/packages/aa/requests-2.31.0-py3-none-any.whl",
			"https/files.pythonhosted.org/packages/bb/requests-2.31.0.tar.gz",
			// The files that describe a distribution belong to its version.
			"https/files.pythonhosted.org/packages/aa/requests-2.31.0-py3-none-any.whl.metadata",
		},
		otherVersionFile: "https/files.pythonhosted.org/packages/cc/requests-2.32.0-py3-none-any.whl",
	},
	{
		ecosystem: "rubygems", name: "nokogiri", version: "1.16.0",
		// A platform gem's file name appends its platform to the version.
		files:            []string{"nokogiri-1.16.0.gem", "nokogiri-1.16.0-x86_64-linux.gem", "nokogiri-1.16.0-java.gem"},
		otherVersionFile: "nokogiri-1.17.0.gem",
	},
}

func file(p versionedPackage, path string) registry.Artifact {
	return registry.Artifact{Ecosystem: p.ecosystem, Name: p.name, Path: path}
}

// A decision scoped to one version applies to every file of that version and
// to no other version, whichever way the ecosystem names its files.
func TestCheck_VersionScopedBlockAppliesToTheFilesOfThatVersion(t *testing.T) {
	for _, p := range versionedPackages {
		store := newFakeStore()
		_, _ = store.SetOverride(context.Background(), "t1", Override{Ecosystem: p.ecosystem, Name: p.name, Version: p.version, Decision: policy.Block, Reason: "bad release"})
		checker := &Checker{Store: store}

		for _, path := range p.files {
			v, err := checker.Check(context.Background(), auth.Principal{TenantID: "t1"}, file(p, path))
			if err != nil || v.Decision != policy.Block {
				t.Errorf("%s %s %s: %+v, %v; want a block", p.ecosystem, p.name, path, v, err)
			}
		}
		v, err := checker.Check(context.Background(), auth.Principal{TenantID: "t1"}, file(p, p.otherVersionFile))
		if err != nil || v.Decision != policy.Allow {
			t.Errorf("%s %s %s: %+v, %v; want the other version allowed", p.ecosystem, p.name, p.otherVersionFile, v, err)
		}
	}
}

// A version-scoped allow exception waives its gate for every file of that
// version, and for no other version.
func TestExceptionFor_VersionScopedExceptionAppliesToTheFilesOfThatVersion(t *testing.T) {
	for _, p := range versionedPackages {
		store := newFakeStore()
		store.overrides[[3]string{p.ecosystem, p.name, p.version}] = Override{Ecosystem: p.ecosystem, Name: p.name, Version: p.version, Decision: policy.Allow, Scope: policy.GateMinAge, Reason: "pinned"}

		for _, path := range p.files {
			o, found, err := ExceptionFor(context.Background(), store, "t1", file(p, path), policy.GateMinAge)
			if err != nil || !found || o.Reason != "pinned" {
				t.Errorf("%s %s %s: %+v, %v, %v; want the exception", p.ecosystem, p.name, path, o, found, err)
			}
			if _, found, _ := ExceptionFor(context.Background(), store, "t1", file(p, path), policy.GateReputation); found {
				t.Errorf("%s %s %s: a min_age exception covers reputation", p.ecosystem, p.name, path)
			}
		}
		if _, found, _ := ExceptionFor(context.Background(), store, "t1", file(p, p.otherVersionFile), policy.GateMinAge); found {
			t.Errorf("%s %s %s: the exception reaches another version", p.ecosystem, p.name, p.otherVersionFile)
		}
	}
}

// A decision for the whole package still applies to every file.
func TestCheck_WholePackageBlockAppliesToEveryFile(t *testing.T) {
	for _, p := range versionedPackages {
		store := newFakeStore()
		_, _ = store.SetOverride(context.Background(), "t1", Override{Ecosystem: p.ecosystem, Name: p.name, Decision: policy.Block})
		checker := &Checker{Store: store}
		for _, path := range append(append([]string{}, p.files...), p.otherVersionFile) {
			if v, _ := checker.Check(context.Background(), auth.Principal{TenantID: "t1"}, file(p, path)); v.Decision != policy.Block {
				t.Errorf("%s %s %s: whole-package block not applied", p.ecosystem, p.name, path)
			}
		}
	}
}

func TestWithVersion(t *testing.T) {
	got := WithVersion(registry.Artifact{Ecosystem: "rubygems", Name: "nokogiri", Path: "nokogiri-1.16.0-java.gem"})
	if got.Version != "1.16.0" {
		t.Errorf("version = %q, want 1.16.0", got.Version)
	}
	// A version already on the artifact (a catalog row, a Maven pull) is kept.
	kept := WithVersion(registry.Artifact{Ecosystem: "pypi", Name: "requests", Version: "9.9.9", Path: "requests-2.31.0.tar.gz"})
	if kept.Version != "9.9.9" {
		t.Errorf("version = %q, want the one it had", kept.Version)
	}
	// An ecosystem that carries its version on the wire has nothing to recover.
	if v := WithVersion(registry.Artifact{Ecosystem: "maven", Name: "g:a", Path: "g/a/1.0/a-1.0.jar"}).Version; v != "" {
		t.Errorf("maven version = %q, want none recovered", v)
	}
}
