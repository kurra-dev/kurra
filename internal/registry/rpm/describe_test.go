package rpm

import (
	"path/filepath"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

func TestAdapter_DescribeContent_ReadsTheHeader(t *testing.T) {
	a := &Adapter{}
	art := registry.Artifact{Ecosystem: "rpm", Path: "Packages/l/langpacks-core-de-4.3-1.fc44.noarch.rpm"}
	if !a.DescribesContent(art) {
		t.Fatal("an .rpm should be described")
	}
	fixture := filepath.Join("..", "..", "rpmheader", "testdata", "rpms", "distro.langpacks-core-de-4.3-1.fc44.noarch.rpm")
	got, ok := a.DescribeContent(t.Context(), art, registry.ContentFile{Path: fixture})
	if !ok || got.Version != "4.3-1.fc44" || got.SourceName != "langpacks" || got.License == "" {
		t.Fatalf("DescribeContent = %+v, %v; want 4.3-1.fc44 built from langpacks, with the license its header states", got, ok)
	}

	for _, p := range []string{"repodata/repomd.xml", "repodata/abc-primary.xml.gz", "Packages/x/readme.txt"} {
		if a.DescribesContent(registry.Artifact{Path: p}) {
			t.Errorf("%s is not a package", p)
		}
	}
	if _, ok := a.DescribeContent(t.Context(), art, registry.ContentFile{Path: filepath.Join(t.TempDir(), "missing")}); ok {
		t.Error("an unreadable file should report no facts")
	}
}

func TestSourceName(t *testing.T) {
	for _, tc := range []struct{ srpm, fallback, want string }{
		{"curl-7.76.1-26.el9_3.2.src.rpm", "libcurl", "curl"},
		{"python-dateutil-2.8.1-7.el9.src.rpm", "python3-dateutil", "python-dateutil"},
		{"kernel-5.14.0-362.8.1.el9_3.nosrc.rpm", "kernel-core", "kernel"},
		{"", "tzdata", "tzdata"},
		{"not-a-source-rpm", "x", "x"},
		{"x.src.rpm", "y", "y"},
	} {
		if got := sourceName(tc.srpm, tc.fallback); got != tc.want {
			t.Errorf("sourceName(%q, %q) = %q, want %q", tc.srpm, tc.fallback, got, tc.want)
		}
	}
}
