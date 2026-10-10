package cache

import (
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

func TestCatalogArtifact_FillsNPMVersionWithoutChangingTheKey(t *testing.T) {
	art := registry.Artifact{Ecosystem: "npm", Name: "@babel/core", Path: "core-7.24.0.tgz"}
	got := catalogArtifact(art)
	if got.Version != "7.24.0" {
		t.Errorf("version = %q, want 7.24.0", got.Version)
	}
	if art.Version != "" {
		t.Error("catalogArtifact modified its argument, which would change its storage key")
	}

	for _, unchanged := range []registry.Artifact{
		{Ecosystem: "npm", Name: "left-pad"},                                  // metadata request, no tarball
		{Ecosystem: "npm", Name: "left-pad", Version: "1.3.0", Path: "x.tgz"}, // hosted publish already set it
		{Ecosystem: "pypi", Name: "requests", Path: "simple/requests/"},       // index page, no file
		{Ecosystem: "composer", Name: "monolog/monolog", Path: "dists/monolog/monolog/abc.zip"},
	} {
		if got := catalogArtifact(unchanged); got != unchanged {
			t.Errorf("catalogArtifact(%+v) = %+v, want unchanged", unchanged, got)
		}
	}
}

func TestCatalogArtifact_FillsPyPIAndRubyGemsVersions(t *testing.T) {
	for _, tc := range []struct {
		art  registry.Artifact
		want string
	}{
		{registry.Artifact{Ecosystem: "pypi", Name: "requests", Path: "https/files.pythonhosted.org/packages/ab/cd/requests-2.31.0-py3-none-any.whl"}, "2.31.0"},
		{registry.Artifact{Ecosystem: "pypi", Name: "requests", Path: "requests-2.31.0.tar.gz"}, "2.31.0"},
		{registry.Artifact{Ecosystem: "pypi", Name: "requests", Path: "https/files.pythonhosted.org/packages/ab/cd/requests-2.34.2-py3-none-any.whl.metadata"}, "2.34.2"},
		{registry.Artifact{Ecosystem: "pypi", Name: "requests", Path: "requests-2.31.0.tar.gz.asc"}, "2.31.0"},
		{registry.Artifact{Ecosystem: "rubygems", Name: "rack", Path: "rack-3.0.8.gem"}, "3.0.8"},
		{registry.Artifact{Ecosystem: "rubygems", Name: "nokogiri", Path: "nokogiri-1.16.0-x86_64-linux.gem"}, "1.16.0"},
	} {
		if got := catalogArtifact(tc.art).Version; got != tc.want {
			t.Errorf("catalogArtifact(%s %s) version = %q, want %q", tc.art.Ecosystem, tc.art.Path, got, tc.want)
		}
	}
}

func TestCatalogArtifact_RubyGemsFileRecordsTheResolvedName(t *testing.T) {
	art := registry.Artifact{Ecosystem: "rubygems", Path: "rails-html-sanitizer-1.4.3.gem", CatalogName: "rails-html-sanitizer"}
	got := catalogArtifact(art)
	if got.Name != "rails-html-sanitizer" || got.Version != "1.4.3" {
		t.Errorf("name/version = %q/%q, want rails-html-sanitizer/1.4.3", got.Name, got.Version)
	}
	if art.Name != "" || art.CacheKey() != "rubygems/rails-html-sanitizer-1.4.3.gem" {
		t.Errorf("the artifact's own Name or cache key changed: %q %q", art.Name, art.CacheKey())
	}

	// No resolved name: the row stays as it was.
	bare := registry.Artifact{Ecosystem: "rubygems", Path: "rake-13.3.0.gem"}
	if got := catalogArtifact(bare); got != bare {
		t.Errorf("catalogArtifact(%+v) = %+v, want unchanged", bare, got)
	}
}

func TestCatalogArtifact_RecordsWhatThePackageFileStates(t *testing.T) {
	art := registry.Artifact{
		Ecosystem: "apt", Name: "libperl5.36", Path: "pool/main/p/perl/libperl5.36_5.36.0-7_amd64.deb",
		CatalogVersion: "1:5.36.0-7", CatalogSource: "perl",
	}
	got := catalogArtifact(art)
	if got.Version != "1:5.36.0-7" || got.CatalogSource != "perl" {
		t.Errorf("version/source = %q/%q, want the file's own", got.Version, got.CatalogSource)
	}
	if art.Version != "" || art.CacheKey() != "apt/libperl5.36/pool/main/p/perl/libperl5.36_5.36.0-7_amd64.deb" {
		t.Errorf("the artifact's own Version or cache key changed: %q %q", art.Version, art.CacheKey())
	}
}
