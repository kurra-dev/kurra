package debfile

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/debfile/debfiletest"
)

func TestReadControlFile_EveryCompression(t *testing.T) {
	for _, comp := range []string{"gz", "xz", "zst", "none"} {
		t.Run(comp, func(t *testing.T) {
			deb := debfiletest.Build(debfiletest.Options{Package: "hello-world", Compression: comp})
			got, err := ReadControlFile(bytes.NewReader(deb))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != debfiletest.ControlFile(debfiletest.Options{Package: "hello-world"}) {
				t.Fatalf("control = %q", got)
			}
		})
	}
}

// The control file is found without reading the data archive: a package cut
// off right after its control archive still gives it.
func TestReadControlFile_StopsAtTheControlArchive(t *testing.T) {
	deb := debfiletest.Build(debfiletest.Options{Package: "cut"})
	i := bytes.Index(deb, []byte("data.tar"))
	if i < 0 {
		t.Fatal("no data member")
	}
	if _, err := ReadControlFile(bytes.NewReader(deb[:i])); err != nil {
		t.Fatalf("a package cut before its data archive: %v", err)
	}
}

func TestReadControlFile_DataArchiveFirst(t *testing.T) {
	control := debfiletest.Gzip(debfiletest.Tar("./control", "Package: late\nVersion: 1\n"))
	deb := debfiletest.AR(
		debfiletest.Member{Name: "debian-binary", Data: []byte("2.0\n")},
		debfiletest.Member{Name: "data.tar.gz", Data: debfiletest.Gzip(debfiletest.Tar("./x", "data"))},
		debfiletest.Member{Name: "control.tar.gz", Data: control},
	)
	got, err := ReadControlFile(bytes.NewReader(deb))
	if err != nil || !strings.HasPrefix(string(got), "Package: late") {
		t.Fatalf("control = %q, err = %v", got, err)
	}
}

func TestReadControlFile_Refusals(t *testing.T) {
	for name, deb := range map[string][]byte{
		"not an archive":      []byte("hello"),
		"empty":               nil,
		"no control archive":  debfiletest.AR(debfiletest.Member{Name: "debian-binary", Data: []byte("2.0\n")}),
		"truncated header":    append([]byte("!<arch>\n"), []byte("debian-binary")...),
		"control not a file":  debfiletest.AR(debfiletest.Member{Name: "control.tar", Data: debfiletest.Tar("./other", "x")}),
		"unknown compression": debfiletest.AR(debfiletest.Member{Name: "control.tar.lz4", Data: []byte("x")}),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ReadControlFile(bytes.NewReader(deb)); !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v, want ErrInvalid", err)
			}
		})
	}
}

func TestReadControlFile_ReadErrorIsNotInvalid(t *testing.T) {
	deb := debfiletest.Build(debfiletest.Options{})
	r := io.MultiReader(bytes.NewReader(deb[:8+60]), errReader{})
	if _, err := ReadControlFile(r); err == nil {
		t.Fatal("want an error")
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("connection reset") }

func TestControlNames(t *testing.T) {
	for _, tc := range []struct {
		name, control, want string
		bad                 bool
	}{
		{"package only", "Package: bash\nVersion: 5\n", "bash", false},
		{"provides with versions", "Package: evil\nProvides: acme-agent (= 1.0), other:any,\n third\nVersion: 1\n", "evil,acme-agent,other,third", false},
		{"field names are case-insensitive", "package: a\nPROVIDES: b\n", "a,b", false},
		{"continuation of another field is not provides", "Package: a\nDescription: x\n Provides: no\n", "a", false},
		{"stops at the first paragraph", "Package: a\n\nPackage: b\nProvides: c\n", "a", false},
		{"no package", "Version: 1\n", "", true},
		{"windows line endings", "Package: a\r\nProvides: b\r\n", "a,b", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ControlNames([]byte(tc.control))
			if tc.bad {
				if !errors.Is(err, ErrInvalid) {
					t.Fatalf("err = %v, want ErrInvalid", err)
				}
				return
			}
			if err != nil || strings.Join(got, ",") != tc.want {
				t.Fatalf("names = %v, err = %v, want %s", got, err, tc.want)
			}
		})
	}
}
