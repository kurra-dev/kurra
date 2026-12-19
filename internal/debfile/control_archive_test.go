package debfile

import (
	"archive/tar"
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/debfile/debfiletest"
)

// dpkg unpacks the control archive and reads the control file left on disk,
// so an entry that could replace the one Parse reads must be refused.
func TestParse_ControlArchiveHasOneControlFile(t *testing.T) {
	control := debfiletest.ControlFile(debfiletest.Options{Package: "acme", Version: "1.0.0"})
	other := debfiletest.ControlFile(debfiletest.Options{Package: "other", Version: "9.0.0"})
	file := func(name, data string) tar.Header {
		return tar.Header{Name: name, Mode: 0o644, Size: int64(len(data)), Typeflag: tar.TypeReg}
	}
	type entry struct {
		h    tar.Header
		data string
	}
	first := entry{file("./control", control), control}
	for name, tc := range map[string]struct {
		entries []entry
		want    string // "" accepts
	}{
		"control and maintainer files":     {[]entry{{tar.Header{Name: "./", Mode: 0o755, Typeflag: tar.TypeDir}, ""}, {file("./md5sums", "x"), "x"}, first, {file("./postinst", "y"), "y"}}, ""},
		"a second control file":            {[]entry{first, {file("./control", other), other}}, "two control files"},
		"a second one, spelled bare":       {[]entry{first, {file("control", other), other}}, "two control files"},
		"a second one, absolute":           {[]entry{first, {file("/control", other), other}}, "two control files"},
		"a second one that is a directory": {[]entry{first, {tar.Header{Name: "./control/", Mode: 0o755, Typeflag: tar.TypeDir}, ""}}, "two control files"},
		"a symlinked directory":            {[]entry{first, {tar.Header{Name: "./d", Linkname: ".", Typeflag: tar.TypeSymlink}, ""}, {file("./d/control", other), other}}, "has a link"},
		"a hard link":                      {[]entry{first, {tar.Header{Name: "./c", Linkname: "./control", Typeflag: tar.TypeLink}, ""}}, "has a link"},
	} {
		t.Run(name, func(t *testing.T) {
			var buf bytes.Buffer
			tw := tar.NewWriter(&buf)
			for _, e := range tc.entries {
				if err := tw.WriteHeader(&e.h); err != nil {
					t.Fatal(err)
				}
				if _, err := tw.Write([]byte(e.data)); err != nil {
					t.Fatal(err)
				}
			}
			if err := tw.Close(); err != nil {
				t.Fatal(err)
			}
			deb := debfiletest.AR(
				debfiletest.Member{Name: "debian-binary", Data: []byte("2.0\n")},
				debfiletest.Member{Name: "control.tar.gz", Data: debfiletest.Gzip(buf.Bytes())},
				debfiletest.Member{Name: "data.tar.gz", Data: debfiletest.Gzip(debfiletest.Tar("./x", "x"))},
			)
			p, err := Parse(bytes.NewReader(deb), int64(len(deb)))
			if tc.want == "" {
				if err != nil || p.Name != "acme" {
					t.Fatalf("Parse = %+v, %v; want acme", p, err)
				}
				return
			}
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse error = %v, want one saying %q", err, tc.want)
			}
		})
	}
}
