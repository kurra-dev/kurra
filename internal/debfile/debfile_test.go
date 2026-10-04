package debfile

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/debfile/debfiletest"
)

func parse(t *testing.T, b []byte) (*Package, error) {
	t.Helper()
	return Parse(bytes.NewReader(b), int64(len(b)))
}

func TestParse_ReadsControlInEveryCompression(t *testing.T) {
	for _, comp := range []string{"gz", "xz", "zst", "none"} {
		t.Run(comp, func(t *testing.T) {
			p, err := parse(t, debfiletest.Build(debfiletest.Options{
				Package: "hello-world", Version: "2:1.2.3~rc1-4+b1", Arch: "arm64", Compression: comp,
				ExtraFields: []string{"Source: hello (1.2.3)", "Depends: libc6 (>= 2.36),\n\tlibfoo1"},
			}))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if p.Name != "hello-world" || p.Architecture != "arm64" || p.Version != "2:1.2.3~rc1-4+b1" {
				t.Fatalf("package = %+v", p)
			}
			if p.Epoch != 2 || p.FileVersion != "1.2.3~rc1-4+b1" || p.Source != "hello" {
				t.Fatalf("epoch/file version/source = %d %q %q", p.Epoch, p.FileVersion, p.Source)
			}
			control := p.Control()
			// A continuation line that began with a tab is written with a space.
			if !strings.Contains(control, "Depends: libc6 (>= 2.36),\n libfoo1\n") {
				t.Fatalf("control = %q", control)
			}
		})
	}
}

func TestParse_DropsFieldsTheIndexComputes(t *testing.T) {
	p, err := parse(t, debfiletest.Build(debfiletest.Options{
		ExtraFields: []string{"Filename: pool/evil.deb", "SHA256: 00", "size: 1", "MD5sum: 00"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range p.Fields {
		switch strings.ToLower(f.Name) {
		case "filename", "sha256", "size", "md5sum":
			t.Fatalf("field %s was kept", f.Name)
		}
	}
}

func TestParse_Rejects(t *testing.T) {
	good := debfiletest.Options{}
	tests := []struct {
		name string
		deb  []byte
		want string
	}{
		{"not an archive", []byte("hello"), "not an ar archive"},
		{"empty", nil, "not an ar archive"},
		{"no marker member", debfiletest.Build(debfiletest.Options{OmitBinary: true}), "first member"},
		{"newer format", debfiletest.Build(debfiletest.Options{BinaryMarker: "3.0\n"}), "unsupported package format"},
		{"no data member", debfiletest.Build(debfiletest.Options{OmitData: true}), "no data archive"},
		{"unknown compression", debfiletest.Build(debfiletest.Options{ControlName: "control.tar.lz4"}), "cannot be decompressed"},
		{"no control archive", debfiletest.AR(
			debfiletest.Member{Name: "debian-binary", Data: []byte("2.0\n")},
			debfiletest.Member{Name: "data.tar.gz", Data: debfiletest.Gzip(debfiletest.Tar("./x", "x"))}), "no control archive"},
		{"two control members", debfiletest.AR(
			debfiletest.Member{Name: "debian-binary", Data: []byte("2.0\n")},
			debfiletest.Member{Name: "control.tar.gz", Data: debfiletest.Gzip(debfiletest.Tar("./control", debfiletest.ControlFile(good)))},
			debfiletest.Member{Name: "control.tar", Data: debfiletest.Tar("./control", debfiletest.ControlFile(good))},
			debfiletest.Member{Name: "data.tar.gz", Data: debfiletest.Gzip(debfiletest.Tar("./x", "x"))}), "two control members"},
		{"control is not gzip", debfiletest.AR(
			debfiletest.Member{Name: "debian-binary", Data: []byte("2.0\n")},
			debfiletest.Member{Name: "control.tar.gz", Data: []byte("not gzip data")},
			debfiletest.Member{Name: "data.tar.gz", Data: debfiletest.Gzip(debfiletest.Tar("./x", "x"))}), "cannot be decompressed"},
		{"no control file in the tar", debfiletest.AR(
			debfiletest.Member{Name: "debian-binary", Data: []byte("2.0\n")},
			debfiletest.Member{Name: "control.tar.gz", Data: debfiletest.Gzip(debfiletest.Tar("./other", "x"))},
			debfiletest.Member{Name: "data.tar.gz", Data: debfiletest.Gzip(debfiletest.Tar("./x", "x"))}), "no control file"},
		{"control larger than the limit", debfiletest.Build(debfiletest.Options{
			Control: debfiletest.ControlFile(good) + "X-Pad: " + strings.Repeat("a", MaxControlBytes) + "\n"}), "larger than"},
		{"decompression bomb", debfiletest.AR(
			debfiletest.Member{Name: "debian-binary", Data: []byte("2.0\n")},
			debfiletest.Member{Name: "control.tar.gz", Data: debfiletest.Gzip(debfiletest.Tar("./big", strings.Repeat("a", maxControlTar+1024)))},
			debfiletest.Member{Name: "data.tar.gz", Data: debfiletest.Gzip(debfiletest.Tar("./x", "x"))}), "expands to more than"},
		{"member larger than the file", truncated(debfiletest.Build(good), 70), "larger than the archive"},
		{"missing Maintainer", debfiletest.Build(debfiletest.Options{Control: "Package: hello\nVersion: 1\nArchitecture: all\nDescription: x\n"}), "no Maintainer"},
		{"blank line in control", debfiletest.Build(debfiletest.Options{Control: debfiletest.ControlFile(good) + "\nExtra: 1\n"}), "single paragraph"},
		{"repeated field", debfiletest.Build(debfiletest.Options{ExtraFields: []string{"Package: other"}}), "repeats"},
		{"bad package name", debfiletest.Build(debfiletest.Options{Package: "Hello_World"}), "package name"},
		{"source architecture", debfiletest.Build(debfiletest.Options{Arch: "source"}), "architecture"},
		{"any architecture", debfiletest.Build(debfiletest.Options{Arch: "any"}), "architecture"},
		{"bad version", debfiletest.Build(debfiletest.Options{Version: "x1.0"}), "version"},
		{"underscore in version", debfiletest.Build(debfiletest.Options{Version: "1.0_1"}), "version"},
		{"bad epoch", debfiletest.Build(debfiletest.Options{Version: "a:1.0"}), "epoch"},
		{"carriage return", debfiletest.Build(debfiletest.Options{Control: strings.ReplaceAll(debfiletest.ControlFile(good), "\n", "\r\n")}), "line endings"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parse(t, tt.deb)
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want an ErrInvalid containing %q", err, tt.want)
			}
		})
	}
}

func truncated(b []byte, n int) []byte { return b[:n] }

func TestParse_InstallerAndDebugPackagesAreUnsupported(t *testing.T) {
	for _, kind := range []string{"udeb", "ddeb"} {
		_, err := parse(t, debfiletest.Build(debfiletest.Options{ExtraFields: []string{"Package-Type: " + kind}}))
		if !errors.Is(err, ErrUnsupportedType) {
			t.Fatalf("%s: err = %v, want ErrUnsupportedType", kind, err)
		}
	}
	if _, err := parse(t, debfiletest.Build(debfiletest.Options{ExtraFields: []string{"Package-Type: deb"}})); err != nil {
		t.Fatalf("Package-Type deb: %v", err)
	}
}

func FuzzParse(f *testing.F) {
	f.Add(debfiletest.Build(debfiletest.Options{}))
	f.Add(debfiletest.Build(debfiletest.Options{Compression: "xz"}))
	f.Add([]byte("!<arch>\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		// Any input either parses or fails with ErrInvalid or ErrUnsupportedType.
		if _, err := Parse(bytes.NewReader(data), int64(len(data))); err != nil &&
			!errors.Is(err, ErrInvalid) && !errors.Is(err, ErrUnsupportedType) {
			t.Fatalf("unexpected error type: %v", err)
		}
	})
}

func TestCompareVersions(t *testing.T) {
	// Each row is ordered: every version is older than the next.
	chains := [][]string{
		{"1.0~rc1", "1.0~rc2", "1.0", "1.0+b1", "1.0.1", "1.1"},
		{"1.9", "1.10", "1.10a", "1.10b"},
		{"1.0-1", "1.0-1+b1", "1.0-2", "1.0-10"},
		{"1.0-1~bpo12+1", "1.0-1"},
		{"2.0", "1:1.0", "1:2.0", "2:0.1"},
		{"1.0", "1.0a"},
		{"1.0~~", "1.0~", "1.0"},
		{"5.2.15-2+b2", "5.2.15-2+b10", "5.2.15-3"},
	}
	for _, chain := range chains {
		for i := range chain {
			for j := range chain {
				got := CompareVersions(chain[i], chain[j])
				want := 0
				if i < j {
					want = -1
				} else if i > j {
					want = 1
				}
				if sign(got) != want {
					t.Errorf("CompareVersions(%q, %q) = %d, want sign %d", chain[i], chain[j], got, want)
				}
			}
		}
	}
	equal := [][2]string{{"1.0", "0:1.0"}, {"1.0-0", "1.0"}, {"1.00", "1.0"}, {"1.0-01", "1.0-1"}}
	for _, p := range equal {
		if got := CompareVersions(p[0], p[1]); got != 0 {
			t.Errorf("CompareVersions(%q, %q) = %d, want 0", p[0], p[1], got)
		}
	}
}

func sign(n int) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	}
	return 0
}
