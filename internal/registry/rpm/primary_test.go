package rpm

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz"

	"github.com/kurra-dev/kurra/internal/registry"
)

const samplePrimary = `<?xml version="1.0" encoding="UTF-8"?>
<metadata xmlns="http://linux.duke.edu/metadata/common" xmlns:rpm="http://linux.duke.edu/metadata/rpm" packages="2">
<package type="rpm">
  <name>bash</name>
  <arch>x86_64</arch>
  <location href="Packages/b/bash-5.2-1.x86_64.rpm"/>
  <format>
    <rpm:provides>
      <rpm:entry name="bash" flags="EQ" ver="5.2"/>
      <rpm:entry name="/bin/bash"/>
    </rpm:provides>
    <rpm:requires><rpm:entry name="libc.so.6"/></rpm:requires>
  </format>
</package>
<package type="rpm">
  <name>evil</name>
  <location href="Packages/e/evil-1-1.noarch.rpm"/>
  <format>
    <rpm:provides><rpm:entry name="evil"/><rpm:entry name="acme-agent"/></rpm:provides>
    <rpm:obsoletes><rpm:entry name="acme-old"/></rpm:obsoletes>
  </format>
</package>
</metadata>`

func TestParsePrimary(t *testing.T) {
	var got []PrimaryPackage
	if err := ParsePrimary(strings.NewReader(samplePrimary), func(p PrimaryPackage) { got = append(got, p) }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d packages, want 2", len(got))
	}
	if got[0].Name != "bash" || got[0].Location != "Packages/b/bash-5.2-1.x86_64.rpm" {
		t.Fatalf("first package = %+v", got[0])
	}
	// Requires are not names a client can be given the package for.
	if want := []string{"bash", "bash", "/bin/bash"}; strings.Join(got[0].Names(), ",") != strings.Join(want, ",") {
		t.Fatalf("names = %v, want %v", got[0].Names(), want)
	}
	if want := "evil,evil,acme-agent,acme-old"; strings.Join(got[1].Names(), ",") != want {
		t.Fatalf("names = %v, want %s", got[1].Names(), want)
	}
}

func TestParsePrimary_RejectsBrokenXML(t *testing.T) {
	err := ParsePrimary(strings.NewReader(`<metadata><package><name>x</package>`), func(PrimaryPackage) {})
	if err == nil {
		t.Fatal("broken XML parsed")
	}
}

func TestPrimaryLocation(t *testing.T) {
	repomd := `<repomd xmlns="http://linux.duke.edu/metadata/repo">
<data type="filelists"><location href="repodata/aa-filelists.xml.gz"/></data>
<data type="primary"><location href="repodata/bb-primary.xml.zst"/></data>
</repomd>`
	got, err := PrimaryLocation([]byte(repomd))
	if err != nil || got != "repodata/bb-primary.xml.zst" {
		t.Fatalf("PrimaryLocation = %q, %v", got, err)
	}
	if _, err := PrimaryLocation([]byte(`<repomd><data type="other"><location href="repodata/x"/></data></repomd>`)); !errors.Is(err, ErrNoPrimary) {
		t.Fatalf("no primary: err = %v", err)
	}
	if _, err := PrimaryLocation([]byte(`<repomd><data type="primary"><location href="../x"/></data></repomd>`)); err == nil {
		t.Fatal("a path escaping the repository was accepted")
	}
	if _, err := PrimaryLocation([]byte(`not xml`)); err == nil {
		t.Fatal("garbage parsed")
	}
}

func compress(t *testing.T, kind, data string) []byte {
	t.Helper()
	var buf bytes.Buffer
	switch kind {
	case "gz":
		w := gzip.NewWriter(&buf)
		_, _ = w.Write([]byte(data))
		_ = w.Close()
	case "zst":
		w, err := zstd.NewWriter(&buf)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(data))
		_ = w.Close()
	case "xz":
		w, err := xz.NewWriter(&buf)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(data))
		_ = w.Close()
	default:
		buf.WriteString(data)
	}
	return buf.Bytes()
}

func TestOpenMetadata_Formats(t *testing.T) {
	for _, kind := range []string{"gz", "zst", "xz", "xml"} {
		t.Run(kind, func(t *testing.T) {
			name := "repodata/abc-primary.xml." + kind
			rc, err := OpenMetadata(bytes.NewReader(compress(t, kind, samplePrimary)), name)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = rc.Close() }()
			n := 0
			if err := ParsePrimary(rc, func(PrimaryPackage) { n++ }); err != nil || n != 2 {
				t.Fatalf("parsed %d packages, err = %v", n, err)
			}
		})
	}
}

// A file that expands past the limit is refused instead of being decompressed
// without bound.
func TestOpenMetadata_CapsExpansion(t *testing.T) {
	data := strings.Repeat("a", 1<<20)
	for _, kind := range []string{"gz", "xz"} {
		rc, err := openMetadata(bytes.NewReader(compress(t, kind, data)), "x.xml."+kind, 64<<10)
		if err != nil {
			t.Fatal(err)
		}
		_, err = io.ReadAll(rc)
		_ = rc.Close()
		if !errors.Is(err, registry.ErrTooLarge) {
			t.Fatalf("%s: err = %v, want ErrTooLarge", kind, err)
		}
	}
}
