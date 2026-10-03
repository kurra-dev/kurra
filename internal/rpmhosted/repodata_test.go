package rpmhosted

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/rpmheader"
	"github.com/kurra-dev/kurra/internal/rpmpackage"
)

// parsedFixture reads a package from the header parser's corpus the way an
// upload does.
func parsedFixture(t *testing.T, name string) rpmpackage.Package {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "rpmheader", "testdata", "rpms", name))
	if err != nil {
		t.Fatal(err)
	}
	h, err := rpmheader.Parse(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	p, msg := packageFromHeader(h)
	if msg != "" {
		t.Fatal(msg)
	}
	p.ContentDigest = sha256Of(b)
	p.SizeBytes = int64(len(b))
	p.CreatedAt = time.Unix(1700000000, 0)
	return p
}

func sha256Of(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func wellFormed(t *testing.T, doc []byte) {
	t.Helper()
	dec := xml.NewDecoder(bytes.NewReader(doc))
	for {
		if _, err := dec.Token(); err == io.EOF {
			return
		} else if err != nil {
			t.Fatalf("not well-formed XML: %v\n%s", err, doc)
		}
	}
}

func TestPrimaryXML_CompletenessOfAReal(t *testing.T) {
	p := parsedFixture(t, "unsigned-v4.vfy-rich-2.5_git1-7.fc44.noarch.rpm")
	raw, err := buildPrimaryXML([]rpmpackage.Package{p})
	if err != nil {
		t.Fatal(err)
	}
	wellFormed(t, raw)
	doc := string(raw)
	for _, want := range []string{
		`packages="1"`, `<name>vfy-rich</name>`, `ver="2.5^git1"`, `rel="7.fc44"`, `<checksum type="sha256" pkgid="YES">`,
		`<location href="Packages/vfy-rich-2.5^git1-7.fc44.noarch.rpm"`,
		`<rpm:provides>`, `<rpm:requires>`, `<rpm:header-range`,
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("primary.xml lacks %q:\n%s", want, doc)
		}
	}
	// createrepo_c leaves rpmlib(...) capabilities out of the requirements.
	if strings.Contains(doc, "rpmlib(") {
		t.Errorf("primary.xml lists an rpmlib requirement:\n%s", doc)
	}
	// Every kind of dependency the package declares is listed, and only those.
	for _, d := range []struct {
		tag  string
		deps []rpmpackage.Dependency
	}{
		{"rpm:conflicts", p.Conflicts}, {"rpm:obsoletes", p.Obsoletes}, {"rpm:recommends", p.Recommends},
		{"rpm:suggests", p.Suggests}, {"rpm:supplements", p.Supplements}, {"rpm:enhances", p.Enhances},
	} {
		if got := strings.Contains(doc, "<"+d.tag+">"); got != (len(d.deps) > 0) {
			t.Errorf("%s listed = %v with %d entries declared", d.tag, got, len(d.deps))
		}
	}
	if len(p.Recommends)+len(p.Suggests)+len(p.Supplements)+len(p.Enhances)+len(p.Conflicts)+len(p.Obsoletes) == 0 {
		t.Error("the fixture declares no conflicts, obsoletes or weak dependencies, so this test proves nothing")
	}
}

func TestPrimaryRequires_AppliesCreaterepoRules(t *testing.T) {
	p := rpmpackage.Package{
		Name: "tool", Version: "1", Release: "1",
		Provides: []rpmpackage.Dependency{{Name: "tool", Flags: rpmpackage.FlagEqual, Version: "1", Release: "1"}, {Name: "libtool.so()(64bit)"}},
		Files:    []rpmpackage.File{{Path: "/usr/bin/tool"}},
		Requires: []rpmpackage.Dependency{
			{Name: "rpmlib(CompressedFileNames)", Flags: rpmpackage.FlagLesserOrEqual, Version: "3.0.4"},
			{Name: "tool", Flags: rpmpackage.FlagEqual, Version: "1", Release: "1"}, // its own provide
			{Name: "libtool.so()(64bit)"}, // its own provide
			{Name: "/usr/bin/tool"},       // its own file
			{Name: "/bin/sh", Pre: true},
			{Name: "/bin/sh", Pre: true}, // duplicate
			{Name: "libc.so.6()(64bit)"},
			{Name: "tool", Flags: rpmpackage.FlagGreaterOrEqual, Version: "2"}, // not what the package provides
		},
	}
	got := primaryRequires(p)
	var names []string
	for _, d := range got {
		names = append(names, d.Name+string(d.Flags))
	}
	want := "/bin/sh libc.so.6()(64bit) toolGE"
	if strings.Join(names, " ") != want {
		t.Fatalf("requires = %v, want %s", names, want)
	}

	raw, err := buildPrimaryXML([]rpmpackage.Package{p})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `<rpm:entry name="/bin/sh" pre="1"`) {
		t.Errorf("a pre-requirement lacks pre=\"1\":\n%s", raw)
	}
	wellFormed(t, raw)
}

func TestPrimaryFiles_OnlyTheFilesCreaterepoPutsInPrimary(t *testing.T) {
	p := rpmpackage.Package{Name: "tool", Version: "1", Release: "1", Arch: "noarch", Files: []rpmpackage.File{
		{Path: "/usr/bin/tool"}, {Path: "/usr/sbin/tool-d"}, {Path: "/etc/tool.conf"}, {Path: "/etc/tool.d", Kind: rpmpackage.FileDir},
		{Path: "/usr/share/doc/tool/README"}, {Path: "/usr/lib/sendmail"}, {Path: "/usr/bin/ghost", Kind: rpmpackage.FileGhost},
	}}
	raw, err := buildPrimaryXML([]rpmpackage.Package{p})
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	for _, want := range []string{"<file>/usr/bin/tool</file>", "<file>/usr/sbin/tool-d</file>", "<file>/etc/tool.conf</file>", `<file type="dir">/etc/tool.d</file>`, "<file>/usr/lib/sendmail</file>"} {
		if !strings.Contains(doc, want) {
			t.Errorf("primary.xml lacks %s", want)
		}
	}
	for _, unwanted := range []string{"README", "ghost"} {
		if strings.Contains(doc, unwanted) {
			t.Errorf("primary.xml lists %s", unwanted)
		}
	}

	// filelists.xml has every file, ghosts included.
	fl, err := buildFilelistsXML([]rpmpackage.Package{p})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"README", `<file type="ghost">/usr/bin/ghost</file>`, `<file type="dir">/etc/tool.d</file>`} {
		if !strings.Contains(string(fl), want) {
			t.Errorf("filelists.xml lacks %s:\n%s", want, fl)
		}
	}
	wellFormed(t, fl)
}

func TestOtherXML_KeepsTheNewestEntriesOldestFirst(t *testing.T) {
	var entries []rpmpackage.ChangelogEntry
	for i := 20; i >= 1; i-- { // the header lists them newest first
		entries = append(entries, rpmpackage.ChangelogEntry{Time: int64(1000 * i), Author: "A", Text: "- change"})
	}
	raw, err := buildOtherXML([]rpmpackage.Package{{Name: "tool", Version: "1", Release: "1", Arch: "noarch", Changelog: entries}})
	if err != nil {
		t.Fatal(err)
	}
	wellFormed(t, raw)
	if got := strings.Count(string(raw), "<changelog "); got != changelogLimit {
		t.Fatalf("changelog entries = %d, want %d", got, changelogLimit)
	}
	first := strings.Index(string(raw), `date="11000"`)
	last := strings.Index(string(raw), `date="20000"`)
	if first < 0 || last < 0 || first > last || strings.Contains(string(raw), `date="10000"`) {
		t.Fatalf("not the newest ten, oldest first:\n%s", raw)
	}
}

func TestGenerate_IsDeterministicAndNamedByChecksum(t *testing.T) {
	pkgs := []rpmpackage.Package{parsedFixture(t, "unsigned-v4.vfy-sup-1.0-1.noarch.rpm"), parsedFixture(t, "unsigned-v6.vfy-big-1.0-1.noarch.hdr.rpm")}
	a, err := generate(pkgs)
	if err != nil {
		t.Fatal(err)
	}
	b, err := generate(pkgs)
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != 3 {
		t.Fatalf("generated %d files, want primary, filelists and other", len(a))
	}
	for i := range a {
		if a[i].Name != b[i].Name || !metadataFileName.MatchString(a[i].Name) {
			t.Errorf("file %d: %q vs %q", i, a[i].Name, b[i].Name)
		}
		if !strings.HasPrefix(a[i].Name, a[i].Checksum+"-"+a[i].Type) {
			t.Errorf("%s is not named by its checksum %s", a[i].Name, a[i].Checksum)
		}
	}
	// A different package list is a different file name.
	c, err := generate(pkgs[:1])
	if err != nil {
		t.Fatal(err)
	}
	if c[0].Name == a[0].Name {
		t.Fatal("two package lists share a primary.xml.gz name")
	}

	repomd, err := buildRepomdXML(7, 1700000000, a)
	if err != nil {
		t.Fatal(err)
	}
	wellFormed(t, repomd)
	for _, f := range a {
		if !strings.Contains(string(repomd), `<location href="repodata/`+f.Name+`"`) {
			t.Errorf("repomd.xml does not name %s", f.Name)
		}
		if !strings.Contains(string(repomd), "<checksum type=\"sha256\">"+f.Checksum+"</checksum>") {
			t.Errorf("repomd.xml lacks the checksum of %s", f.Name)
		}
	}
	if !strings.Contains(string(repomd), "<revision>7</revision>") {
		t.Errorf("repomd.xml lacks its revision:\n%s", repomd)
	}
}

func TestParsePackageFilename(t *testing.T) {
	for _, tc := range []struct {
		in                           string
		name, version, release, arch string
		ok                           bool
	}{
		{"bash-5.2.15-1.fc38.x86_64.rpm", "bash", "5.2.15", "1.fc38", "x86_64", true},
		{"python3-pip-23.2.1-1.fc38.noarch.rpm", "python3-pip", "23.2.1", "1.fc38", "noarch", true},
		{"vfy-rich-2.5^git1-7.fc44.noarch.rpm", "vfy-rich", "2.5^git1", "7.fc44", "noarch", true},
		{"not-an-rpm.txt", "", "", "", "", false},
		{"toofew.rpm", "", "", "", "", false},
		{"onlyname-1.0.rpm", "", "", "", "", false},
		{".rpm", "", "", "", "", false},
	} {
		name, version, release, arch, ok := parsePackageFilename(tc.in)
		if ok != tc.ok || name != tc.name || version != tc.version || release != tc.release || arch != tc.arch {
			t.Errorf("parsePackageFilename(%q) = %q %q %q %q %v", tc.in, name, version, release, arch, ok)
		}
	}
}

func TestPackageFromHeader_RefusesWhatIsNotHosted(t *testing.T) {
	good := &rpmheader.Package{Name: "tool", Version: "1.0", Release: "1", Arch: "noarch"}
	if _, msg := packageFromHeader(good); msg != "" {
		t.Fatalf("a plain package is refused: %s", msg)
	}
	for _, tc := range []struct {
		name   string
		mutate func(p *rpmheader.Package)
	}{
		{"source package", func(p *rpmheader.Package) { p.Arch = "src" }},
		{"no source package", func(p *rpmheader.Package) { p.Arch = "nosrc" }},
		{"slash in the name", func(p *rpmheader.Package) { p.Name = "a/b" }},
		{"leading dash in the name", func(p *rpmheader.Package) { p.Name = "-x" }},
		{"space in the name", func(p *rpmheader.Package) { p.Name = "a b" }},
		{"dash in the version", func(p *rpmheader.Package) { p.Version = "1-0" }},
		{"odd architecture", func(p *rpmheader.Package) { p.Arch = "x86/64" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := *good
			tc.mutate(&p)
			if _, msg := packageFromHeader(&p); msg == "" {
				t.Fatal("accepted")
			}
		})
	}
}
