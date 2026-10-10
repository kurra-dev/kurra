package apt

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kurra-dev/kurra/internal/debfile/debfiletest"
	"github.com/kurra-dev/kurra/internal/registry"
)

func TestAdapter_DescribeContent_ReadsTheEpochAndSource(t *testing.T) {
	deb := debfiletest.Build(debfiletest.Options{
		Package:     "libperl5.36",
		Version:     "1:5.36.0-7+deb12u3",
		ExtraFields: []string{"Source: perl (5.36.0-7+deb12u3)"},
	})
	path := filepath.Join(t.TempDir(), "libperl5.36_5.36.0-7+deb12u3_amd64.deb")
	if err := os.WriteFile(path, deb, 0o600); err != nil {
		t.Fatal(err)
	}

	a := &Adapter{}
	art := registry.Artifact{Ecosystem: "apt", Path: "pool/main/p/perl/libperl5.36_5.36.0-7+deb12u3_amd64.deb"}
	if !a.DescribesContent(art) {
		t.Fatal("a .deb should be described")
	}
	got, ok := a.DescribeContent(t.Context(), art, registry.ContentFile{Path: path})
	if !ok || got.Version != "1:5.36.0-7+deb12u3" || got.SourceName != "perl" {
		t.Fatalf("DescribeContent = %+v, %v; want the epoch version and source perl", got, ok)
	}

	if a.DescribesContent(registry.Artifact{Path: "dists/bookworm/InRelease"}) {
		t.Error("an index file is not a package")
	}
	if _, ok := a.DescribeContent(t.Context(), art, registry.ContentFile{Path: filepath.Join(t.TempDir(), "missing")}); ok {
		t.Error("an unreadable file should report no facts")
	}
}
