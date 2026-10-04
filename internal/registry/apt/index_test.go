package apt

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/ulikunitz/xz"
)

func TestIsPackagesIndex(t *testing.T) {
	for p, want := range map[string]bool{
		"dists/stable/main/binary-amd64/Packages":                                  true,
		"dists/stable/main/binary-amd64/Packages.gz":                               true,
		"dists/stable/main/binary-amd64/Packages.xz":                               true,
		"dists/stable/updates/main/binary-arm64/Packages.bz2":                      true,
		"dists/stable/main/binary-amd64/Packages.diff/Index":                       false,
		"dists/stable/main/binary-amd64/Release":                                   false,
		"dists/stable/main/source/Sources.gz":                                      false,
		"dists/stable/main/Contents-amd64.gz":                                      false,
		"dists/stable/main/binary-amd64/by-hash/SHA256/" + strings.Repeat("a", 64): false,
		"Packages.gz":      true,
		"sub/dir/Packages": true,
		"sub/dir/Sources":  false,
	} {
		if got := IsPackagesIndex(p); got != want {
			t.Errorf("IsPackagesIndex(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestIsPackagesByHash(t *testing.T) {
	hash := strings.Repeat("a", 64)
	for p, want := range map[string]bool{
		"dists/stable/main/binary-amd64/by-hash/SHA256/" + hash:        true,
		"dists/stable/updates/main/binary-i386/by-hash/SHA256/" + hash: true,
		"dists/stable/main/i18n/by-hash/SHA256/" + hash:                false,
		"dists/stable/main/Contents-amd64.gz":                          false,
		"dists/stable/by-hash/SHA256/" + hash:                          false,
		"dists/stable/main/binary-amd64/Packages.gz":                   false,
	} {
		if got := IsPackagesByHash(p); got != want {
			t.Errorf("IsPackagesByHash(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestReleaseDir(t *testing.T) {
	for p, want := range map[string]string{
		"dists/stable/main/binary-amd64/Packages.gz": "dists/stable",
		"Packages.gz":       "",
		"flat/sub/Packages": "flat/sub",
	} {
		if got := ReleaseDir(p); got != want {
			t.Errorf("ReleaseDir(%q) = %q, want %q", p, got, want)
		}
	}
}

const sampleIndex = "Package: alpha\nVersion: 1.0\nProvides: virtual-one, virtual-two\nDescription: first\n Package: not-a-field\n\n" +
	"Package: beta\nVersion: 2.0\nDescription: second\n\n"

func gzipped(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func xzipped(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw, err := xz.NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := zw.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// An index is read whatever its compression, which is told from its bytes
// because a by-hash file's name says nothing about it.
func TestOpenIndexAndHasPackage(t *testing.T) {
	for name, raw := range map[string][]byte{
		"plain": []byte(sampleIndex),
		"gzip":  gzipped(t, sampleIndex),
		"xz":    xzipped(t, sampleIndex),
	} {
		t.Run(name, func(t *testing.T) {
			for pkg, want := range map[string]bool{
				"alpha": true, "beta": true, "alph": false, "virtual-one": false, "not-a-field": false, "ALPHA": false,
			} {
				plain, err := OpenIndex(bytes.NewReader(raw))
				if err != nil {
					t.Fatal(err)
				}
				got, err := HasPackage(plain, pkg)
				if err != nil {
					t.Fatal(err)
				}
				if got != want {
					t.Errorf("HasPackage(%q) = %v, want %v", pkg, got, want)
				}
			}
		})
	}
}

// A line longer than the read buffer does not hide the stanzas after it.
func TestHasPackage_VeryLongLines(t *testing.T) {
	long := "Package: first\nDescription: " + strings.Repeat("x", 200<<10) + "\n\nPackage: second\n\n"
	for pkg, want := range map[string]bool{"first": true, "second": true, "third": false} {
		got, err := HasPackage(strings.NewReader(long), pkg)
		if err != nil || got != want {
			t.Errorf("HasPackage(%q) = %v, %v; want %v", pkg, got, err, want)
		}
	}
}

func TestOpenIndex_RefusesABrokenStream(t *testing.T) {
	if _, err := OpenIndex(bytes.NewReader([]byte{0x1f, 0x8b, 0x08, 0, 0, 0})); err == nil {
		t.Error("a truncated gzip header was accepted")
	}
}

// An index that uncompresses to more than the cap is an error, not an endless
// read.
func TestCappedReader(t *testing.T) {
	c := &cappedReader{r: strings.NewReader(strings.Repeat("a", 100)), left: 10}
	_, err := io.ReadAll(c)
	if !errors.Is(err, ErrIndexTooLarge) {
		t.Fatalf("err = %v, want ErrIndexTooLarge", err)
	}
}
