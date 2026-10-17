package fixture

import (
	"bytes"
	"compress/gzip"
	"io"
	"testing"
)

func TestAPKPublishedPackageHoldsItsMarker(t *testing.T) {
	file := APKPublishedPackage("conf-pub", "1.0-r0", "conformance-published:conf-pub=1.0-r0")

	// An unsigned package is a control segment and a data segment, each its own
	// gzip stream; read as one, the marker is in the text.
	zr, err := gzip.NewReader(bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	all, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"pkgname = conf-pub", "pkgver = 1.0-r0", "datahash = ", "opt/conformance/conf-pub/marker.txt", "conformance-published:conf-pub=1.0-r0"} {
		if !bytes.Contains(all, []byte(want)) {
			t.Errorf("package lacks %q", want)
		}
	}
	if bytes.Contains(all, []byte(".SIGN.")) {
		t.Error("the package is signed")
	}
}
