package apk

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kurra-dev/kurra/internal/apkfile/apkfiletest"
	"github.com/kurra-dev/kurra/internal/registry"
)

func TestAdapter_DescribeContent_ReadsTheOrigin(t *testing.T) {
	data := apkfiletest.Build(apkfiletest.Options{Name: "curl-dev", Version: "8.5.0-r0", Origin: "curl"})
	path := filepath.Join(t.TempDir(), "curl-dev-8.5.0-r0.apk")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	a := &Adapter{}
	art := registry.Artifact{Ecosystem: "apk", Path: "v3.20/main/x86_64/curl-dev-8.5.0-r0.apk"}
	if !a.DescribesContent(art) {
		t.Fatal("a .apk should be described")
	}
	got, ok := a.DescribeContent(t.Context(), art, registry.ContentFile{Path: path})
	if !ok || got.SourceName != "curl" || got.Version != "8.5.0-r0" || got.License != "MIT" {
		t.Fatalf("DescribeContent = %+v, %v; want origin curl at 8.5.0-r0 under MIT (the license in .PKGINFO)", got, ok)
	}

	if a.DescribesContent(registry.Artifact{Path: "v3.20/main/x86_64/APKINDEX.tar.gz"}) {
		t.Error("an index is not a package")
	}
	if _, ok := a.DescribeContent(t.Context(), art, registry.ContentFile{Path: filepath.Join(t.TempDir(), "missing")}); ok {
		t.Error("an unreadable file should report no facts")
	}
}
