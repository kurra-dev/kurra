package terraformhosted

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

// The link checks compare names case-folded. On a case-insensitive file system
// (the default on macOS and Windows) "s" is the symbolic link "S", so the link
// "s/d1/d2/lnk" is created at "d1/d2/lnk" and its target "../../../x" leaves
// the module directory, and "s/d1/d2/LNK/payload" is then written through it.
func TestValidateModuleArchiveRefusesCaseAliasedLinks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.tar.gz")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)
	add := func(h tar.Header, body string) {
		h.Mode = 0o644
		h.Size = int64(len(body))
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	add(tar.Header{Name: "main.tf", Typeflag: tar.TypeReg}, "")
	add(tar.Header{Name: "S", Typeflag: tar.TypeSymlink, Linkname: "."}, "")
	add(tar.Header{Name: "s/d1/d2/lnk", Typeflag: tar.TypeSymlink, Linkname: "../../../x"}, "")
	add(tar.Header{Name: "s/d1/d2/LNK/payload", Typeflag: tar.TypeReg}, "x")
	for _, c := range []interface{ Close() error }{tw, gw, f} {
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
	}

	if err := validateModuleArchive(path); err == nil {
		t.Errorf("validateModuleArchive accepted an archive whose links escape the module directory on a case-insensitive file system")
	}
}
