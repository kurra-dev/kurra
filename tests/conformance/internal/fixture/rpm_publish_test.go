package fixture

import (
	"bytes"
	"testing"
)

func TestRPMPublishedPackageHoldsItsMarker(t *testing.T) {
	file := RPMPublishedPackage("conf-pub", "1.0-1", "conformance-published:conf-pub@1.0-1")

	// An rpm starts with its lead's magic, and the header strings are stored as
	// they are, so the name and the marker are in the bytes.
	if !bytes.HasPrefix(file, []byte{0xed, 0xab, 0xee, 0xdb}) {
		t.Fatalf("not an rpm: starts %x", file[:4])
	}
	for _, want := range []string{"conf-pub", "conformance-published:conf-pub@1.0-1"} {
		if !bytes.Contains(file, []byte(want)) {
			t.Errorf("package lacks %q", want)
		}
	}
	// The payload is compressed, so the file path is in the header only.
	if !bytes.Contains(file, []byte("/opt/conformance/conf-pub")) {
		t.Error("package does not list its marker file")
	}
}
