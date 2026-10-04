package apthosted

import (
	"bytes"
	"compress/gzip"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/ulikunitz/xz"

	"github.com/kurra-dev/kurra/internal/aptpackage"
)

func listed(name, version, arch, component string) aptpackage.Listed {
	return aptpackage.Listed{
		Package: aptpackage.Package{
			Name: name, Version: version, FileVersion: version, Arch: arch, SHA256: "s256-" + name + version, SHA512: "s512", MD5: "md5", SizeBytes: 42,
			Control: "Package: " + name + "\nVersion: " + version + "\nArchitecture: " + arch + "\nMaintainer: T <t@example.test>\nDescription: d\n",
		},
		Component: component,
	}
}

// field returns the value of a Release or Packages field.
func field(doc, name string) string {
	for _, line := range strings.Split(doc, "\n") {
		if v, ok := strings.CutPrefix(line, name+":"); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func TestSuiteArchitectures(t *testing.T) {
	tests := []struct {
		name     string
		listed   []aptpackage.Listed
		declared []string
		want     string
	}{
		{"concrete architectures of the packages", []aptpackage.Listed{listed("a", "1", "arm64", "main"), listed("b", "1", "amd64", "main")}, nil, "amd64 arm64"},
		{"all is not declared next to a concrete one", []aptpackage.Listed{listed("a", "1", "all", "main"), listed("b", "1", "amd64", "main")}, nil, "amd64"},
		{"declared architectures are added", []aptpackage.Listed{listed("a", "1", "all", "main")}, []string{"arm64", "amd64"}, "amd64 arm64"},
		{"only all and nothing declared", []aptpackage.Listed{listed("a", "1", "all", "main")}, nil, "all"},
		{"nothing listed", nil, nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := strings.Join(suiteArchitectures(tt.listed, tt.declared), " "); got != tt.want {
				t.Errorf("architectures = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestPackagesIndex_OrdersStanzasAndAddsLocatingFields(t *testing.T) {
	rows := []aptpackage.Listed{
		listed("zed", "1.0", "amd64", "main"),
		listed("alpha", "2.0", "amd64", "main"),
		listed("indep", "1.0", "all", "main"),
		listed("arm", "1.0", "arm64", "main"),
		listed("contrib-tool", "1.0", "amd64", "contrib"),
	}
	got := string(packagesIndex(rows, "main", "amd64"))
	var names []string
	for _, stanza := range strings.Split(strings.TrimSpace(got), "\n\n") {
		names = append(names, field(stanza, "Package"))
	}
	if strings.Join(names, " ") != "alpha indep zed" {
		t.Fatalf("stanzas = %v, want alpha indep zed (this component and architecture, all included, by name)", names)
	}
	want := "Filename: pool/a/alpha/alpha_2.0_amd64.deb\nSize: 42\nMD5sum: md5\nSHA256: s256-alpha2.0\nSHA512: s512\n\n"
	if !strings.Contains(got, want) {
		t.Fatalf("index lacks the locating fields:\n%s", got)
	}
	if got := string(packagesIndex(rows, "main", "all")); !strings.Contains(got, "Package: indep") || strings.Contains(got, "Package: zed") {
		t.Fatalf("the all index lists only architecture-independent packages:\n%s", got)
	}
	if got := packagesIndex(rows, "main", "riscv64"); !strings.Contains(string(got), "Package: indep") || strings.Contains(string(got), "Package: zed") {
		t.Fatalf("an architecture with no packages of its own lists the all ones:\n%s", got)
	}
	if got := packagesIndex(nil, "main", "amd64"); len(got) != 0 {
		t.Fatalf("an empty index has %d bytes", len(got))
	}
}

func TestPackagesIndex_SortsVersionsOfOnePackageByDebianOrder(t *testing.T) {
	rows := []aptpackage.Listed{listed("p", "1.10", "amd64", "main"), listed("p", "1.9", "amd64", "main"), listed("p", "1.9~rc1", "amd64", "main")}
	var versions []string
	for _, stanza := range strings.Split(strings.TrimSpace(string(packagesIndex(rows, "main", "amd64"))), "\n\n") {
		versions = append(versions, field(stanza, "Version"))
	}
	if strings.Join(versions, " ") != "1.9~rc1 1.9 1.10" {
		t.Fatalf("versions = %v", versions)
	}
}

func TestIndexFiles_HaveThreeFormsWithTheSameContentAndAreDeterministic(t *testing.T) {
	rows := []aptpackage.Listed{listed("a", "1", "amd64", "main"), listed("b", "1", "amd64", "extra")}
	files, err := indexFiles(rows, []string{"amd64", "arm64"})
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range files {
		paths = append(paths, f.path)
	}
	want := "extra/binary-amd64/Packages extra/binary-amd64/Packages.gz extra/binary-amd64/Packages.xz extra/binary-arm64/Packages extra/binary-arm64/Packages.gz extra/binary-arm64/Packages.xz " +
		"main/binary-amd64/Packages main/binary-amd64/Packages.gz main/binary-amd64/Packages.xz main/binary-arm64/Packages main/binary-arm64/Packages.gz main/binary-arm64/Packages.xz"
	if strings.Join(paths, " ") != want {
		t.Fatalf("paths = %v", paths)
	}
	byPath := map[string]indexFile{}
	for _, f := range files {
		byPath[f.path] = f
	}
	plain := byPath["main/binary-amd64/Packages"]
	zr, err := gzip.NewReader(bytes.NewReader(byPath["main/binary-amd64/Packages.gz"].data))
	if err != nil {
		t.Fatal(err)
	}
	gunzipped, _ := io.ReadAll(zr)
	xr, err := xz.NewReader(bytes.NewReader(byPath["main/binary-amd64/Packages.xz"].data))
	if err != nil {
		t.Fatal(err)
	}
	unxz, _ := io.ReadAll(xr)
	if !bytes.Equal(gunzipped, plain.data) || !bytes.Equal(unxz, plain.data) {
		t.Fatal("the compressed forms do not decompress to the plain index")
	}
	// An architecture with no packages still has its (empty) index.
	if f := byPath["main/binary-arm64/Packages"]; len(f.data) != 0 {
		t.Fatalf("empty index has %d bytes", len(f.data))
	}

	again, err := indexFiles(rows, []string{"amd64", "arm64"})
	if err != nil {
		t.Fatal(err)
	}
	for i := range files {
		if files[i].sha256 != again[i].sha256 || files[i].sha512 != again[i].sha512 {
			t.Fatalf("%s is not deterministic", files[i].path)
		}
	}
}

func TestReleaseFile(t *testing.T) {
	rows := []aptpackage.Listed{listed("a", "1", "amd64", "main")}
	files, _ := indexFiles(rows, []string{"amd64"})
	date := time.Date(2026, 10, 4, 12, 30, 45, 0, time.UTC)
	until := date.Add(48 * time.Hour)
	release := string(releaseFile("Acme", "Acme apt", "stable", []string{"amd64"}, []string{"main"}, date, &until, files))

	for name, want := range map[string]string{
		"Origin": "Acme", "Label": "Acme apt", "Suite": "stable", "Codename": "stable",
		"Date": "Sun, 04 Oct 2026 12:30:45 UTC", "Valid-Until": "Tue, 06 Oct 2026 12:30:45 UTC",
		"Architectures": "amd64", "Components": "main", "Acquire-By-Hash": "yes",
	} {
		if got := field(release, name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	// Both SHA256 and SHA512 list every file, including the uncompressed one.
	for _, section := range []string{"SHA256:", "SHA512:"} {
		i := strings.Index(release, section)
		if i < 0 {
			t.Fatalf("no %s section", section)
		}
		for _, f := range files {
			if !strings.Contains(release[i:], " "+f.path+"\n") {
				t.Errorf("%s does not list %s", section, f.path)
			}
		}
	}
	if strings.Contains(release, "MD5Sum") {
		t.Error("Release lists MD5Sum")
	}
	if !strings.HasSuffix(release, "\n") || strings.Contains(release, "\r") {
		t.Error("Release is not newline-terminated text")
	}
	if noExpiry := string(releaseFile("o", "l", "stable", nil, nil, date, nil, nil)); strings.Contains(noExpiry, "Valid-Until") {
		t.Error("a Release without a period has Valid-Until")
	}
}

func TestNormalizeText(t *testing.T) {
	a := normalizeText([]byte("Origin: x  \r\nSuite: y\t\n\n\n"))
	b := normalizeText([]byte("Origin: x\nSuite: y"))
	if a != b {
		t.Errorf("%q != %q", a, b)
	}
	if normalizeText([]byte("Origin: x\nSuite: y")) == normalizeText([]byte("Origin: x\nSuite: z")) {
		t.Error("different text normalizes equal")
	}
}
