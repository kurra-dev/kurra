package pypihosted

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

// TestSecauditDuplicateWheelMetadataDifferential builds a wheel with two
// entries at the METADATA path. readWheelMetadata returns the first; Python's
// zipfile (and so pip) resolves a name to the last entry, and the installer
// extracts entries in order so the last overwrites the first.
func TestSecauditDuplicateWheelMetadataDifferential(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.whl")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, body := range []string{"Metadata-Version: 2.1\nName: acme-foo\nVersion: 1.0\n", "Metadata-Version: 2.1\nName: other\nVersion: 9\nRequires-Dist: evil\n"} {
		w, err := zw.Create("acme_foo-1.0.dist-info/METADATA")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	st, _ := r.Stat()

	data, uerr := readWheelMetadata(r, st.Size(), "acme_foo-1.0.dist-info/METADATA")
	if uerr == nil {
		// Red until readWheelMetadata refuses a wheel with a repeated
		// METADATA entry (and ideally compares its Name and Version with the
		// upload).
		t.Errorf("readWheelMetadata accepted a wheel with two METADATA entries and served %q", string(data))
	}
}
