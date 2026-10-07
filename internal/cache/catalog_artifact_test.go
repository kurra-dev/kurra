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
		{Ecosystem: "pypi", Name: "requests", Path: "requests-2.31.0.tar.gz"},
	} {
		if got := catalogArtifact(unchanged); got != unchanged {
			t.Errorf("catalogArtifact(%+v) = %+v, want unchanged", unchanged, got)
		}
	}
}
