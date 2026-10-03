package rpmheader_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/packet"

	"github.com/kurra-dev/kurra/internal/rpmheader"
	"github.com/kurra-dev/kurra/internal/rpmheader/rpmheadertest"
)

func parse(b []byte) (*rpmheader.Package, error) {
	return rpmheader.Parse(bytes.NewReader(b), int64(len(b)))
}

// parseAllocs parses b and reports the bytes allocated while doing so.
func parseAllocs(b []byte) (*rpmheader.Package, error, uint64) {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	p, err := parse(b)
	runtime.ReadMemStats(&after)
	return p, err, after.TotalAlloc - before.TotalAlloc
}

// Probes the wrapper must reject; the old parser crashed, allocated up
// to 32 GiB, or silently accepted these (parser report §1).
var rejected = []string{"C", "C2", "D", "D2", "E", "F", "G", "G2", "G3", "H", "H2", "I", "J", "K", "K2", "O", "P", "Q", "T", "U", "V"}

func TestParse_HostileCorpus_RejectedWithoutPanicOrLargeAllocation(t *testing.T) {
	corpus := rpmheadertest.Hostile()
	for _, name := range rejected {
		t.Run(name, func(t *testing.T) {
			p, err, alloc := parseAllocs(corpus[name])
			if !errors.Is(err, rpmheader.ErrInvalid) {
				t.Fatalf("Parse(%s) = %+v, %v; want ErrInvalid", name, p, err)
			}
			if alloc > 1<<20 {
				t.Fatalf("Parse(%s) allocated %d bytes from a %d-byte file", name, alloc, len(corpus[name]))
			}
		})
	}
}

// D2 is the 264-byte file that made the old parser allocate 32 GiB.
func TestParse_D2_RejectedCheaply(t *testing.T) {
	d2 := rpmheadertest.Hostile()["D2"]
	if len(d2) != 264 {
		t.Fatalf("D2 is %d bytes, want 264", len(d2))
	}
	_, err, alloc := parseAllocs(d2)
	if !errors.Is(err, rpmheader.ErrInvalid) || alloc > 64<<10 {
		t.Fatalf("err = %v, allocated %d bytes", err, alloc)
	}
}

func TestParse_HostileCorpus_WellFormedProbesParse(t *testing.T) {
	corpus := rpmheadertest.Hostile()

	a, err := parse(corpus["A"])
	if err != nil {
		t.Fatalf("A: %v", err)
	}
	if len(a.Supplements) != 1 || a.Supplements[0].Name != "langpack-foo" || len(a.Suggests) != 0 {
		t.Fatalf("A: supplements %+v suggests %+v", a.Supplements, a.Suggests)
	}

	a2, err := parse(corpus["A2"])
	if err != nil {
		t.Fatalf("A2: %v", err)
	}
	if len(a2.Suggests) != 1 || a2.Suggests[0].Flags != 0x2000000 || len(a2.Supplements) != 2 || a2.Supplements[1].Name != "p2" {
		t.Fatalf("A2: suggests %+v supplements %+v", a2.Suggests, a2.Supplements)
	}

	b, err := parse(corpus["B"])
	if err != nil {
		t.Fatalf("B: %v", err)
	}
	if len(b.Files) != 1 || b.Files[0].Path != "/opt/big.img" || b.Files[0].Size != 1<<32 {
		t.Fatalf("B: files %+v", b.Files)
	}

	// librpm rejects a STRING with count 3; the library returns its first value.
	s, err := parse(corpus["S"])
	if err != nil || s.Summary != "a" {
		t.Fatalf("S: %+v, %v", s, err)
	}
}

func TestParse_FuzzCrasher(t *testing.T) {
	raw, err := os.ReadFile("testdata/fuzz/FuzzParse/9933d4c129f07a4a")
	if err != nil {
		t.Fatal(err)
	}
	line := strings.TrimSpace(strings.SplitN(string(raw), "\n", 2)[1])
	b, err := strconv.Unquote(strings.TrimSuffix(strings.TrimPrefix(line, "[]byte("), ")"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parse([]byte(b)); !errors.Is(err, rpmheader.ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
}

func TestParse_Valid(t *testing.T) {
	p, err := parse(rpmheadertest.Valid())
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "foo" || p.Version != "1.0" || p.Release != "1" || p.Arch != "noarch" || p.Format != 4 {
		t.Fatalf("got %+v", p)
	}
}

func TestDependencyEVR(t *testing.T) {
	for _, tc := range []struct {
		in       string
		epoch    int
		ver, rel string
	}{
		{"", 0, "", ""},
		{"1.0", 0, "1.0", ""},
		{"3:2.5^git1-7.fc44", 3, "2.5^git1", "7.fc44"},
		{"x:1-2", 0, "1", "2"},
	} {
		e, v, r := rpmheader.Dependency{Version: tc.in}.EVR()
		if e != tc.epoch || v != tc.ver || r != tc.rel {
			t.Errorf("EVR(%q) = %d %q %q", tc.in, e, v, r)
		}
	}
}

// golden is createrepo_c 1.2.1's metadata for each fixture
// (--general-compress-type=gz), extracted from its primary, filelists
// and other XML.
type golden struct {
	Name, Arch, Epoch, Version, Release, Summary, License string
	BuildTime                                             int64 `json:"build_time"`
	Installed, Archive                                    uint64
	HeaderStart                                           int64 `json:"header_start"`
	HeaderEnd                                             int64 `json:"header_end"`
	Deps                                                  map[string][][]string
	PrimaryFiles                                          [][]string `json:"primary_files"`
	Files                                                 [][]string
	Changelog                                             []struct {
		Author string
		Date   int64
	}
}

// Fixtures under testdata/rpms are small real rpms (rpmbuild on Fedora 44,
// Fedora 44 and CentOS/EPEL packages); *.hdr.rpm ones are cut after the
// main header, which is all Parse reads.
func TestParse_MatchesCreaterepoC(t *testing.T) {
	raw, err := os.ReadFile("testdata/createrepo_c.golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]golden
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir("testdata/rpms")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(want) {
		t.Fatalf("%d fixtures, %d golden entries", len(entries), len(want))
	}
	for _, ent := range entries {
		t.Run(ent.Name(), func(t *testing.T) {
			g, ok := want[ent.Name()]
			if !ok {
				t.Fatal("no golden entry")
			}
			b, err := os.ReadFile(filepath.Join("testdata/rpms", ent.Name()))
			if err != nil {
				t.Fatal(err)
			}
			p, err := parse(b)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			compareGolden(t, p, g)
		})
	}
}

func compareGolden(t *testing.T, p *rpmheader.Package, g golden) {
	t.Helper()
	check := func(field string, got, want any) {
		t.Helper()
		if gs, ws := jsonString(got), jsonString(want); gs != ws {
			t.Errorf("%s:\n got  %s\n want %s", field, gs, ws)
		}
	}
	check("nevra", []string{p.Name, strconv.Itoa(p.Epoch), p.Version, p.Release, p.Arch}, []string{g.Name, g.Epoch, g.Version, g.Release, g.Arch})
	check("summary", p.Summary, g.Summary)
	check("license", p.License, g.License)
	check("build time", p.BuildTime.Unix(), g.BuildTime)
	check("installed size", p.InstalledSize, g.Installed)
	check("archive size", p.ArchiveSize, g.Archive)
	check("header range", []int64{p.HeaderStart, p.HeaderEnd}, []int64{g.HeaderStart, g.HeaderEnd})

	got := createrepoDeps(p)
	for _, kind := range []string{"provides", "requires", "conflicts", "obsoletes", "recommends", "suggests", "supplements", "enhances"} {
		check(kind, nonNil(got[kind]), nonNil(g.Deps[kind]))
	}
	var all, primary [][]string
	for _, f := range p.Files {
		entry := []string{f.Path, fileType(f)}
		all = append(all, entry)
		if isPrimaryFile(f.Path) {
			primary = append(primary, entry)
		}
	}
	check("files", nonNil(all), nonNil(g.Files))
	check("primary files", nonNil(primary), nonNil(g.PrimaryFiles))

	type cl struct {
		Author string
		Date   int64
	}
	var wantCL []cl
	for _, c := range g.Changelog {
		wantCL = append(wantCL, cl(c))
	}
	var gotCL []cl
	for _, c := range createrepoChangelog(p.Changelog) {
		gotCL = append(gotCL, cl{c.Author, c.Time})
	}
	check("changelog", gotCL, wantCL)
}

func jsonString(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func nonNil(v [][]string) [][]string {
	if v == nil {
		return [][]string{}
	}
	return v
}

// The rest of this file applies createrepo_c 1.2.1's own rules
// (parsehdr.c, misc.c, xml_dump_primary.c) to the parsed header, so the
// comparison above checks the header data, not those rules.

const (
	senseMissingOK = 1 << 19
	sensePre       = 1<<6 | 1<<9 | 1<<10 | 1<<7 | 1<<5 // PREREQ, SCRIPT_PRE/POST, PRETRANS, POSTTRANS
)

func flagString(f uint32) string {
	switch f & 0xf {
	case 2:
		return "LT"
	case 4:
		return "GT"
	case 8:
		return "EQ"
	case 10:
		return "LE"
	case 12:
		return "GE"
	}
	return ""
}

func depEntry(d rpmheader.Dependency, pre bool) []string {
	fs := flagString(d.Flags)
	var e, v, r string
	if fs != "" && d.Version != "" {
		e, v, r = "0", d.Version, ""
		if i := strings.IndexByte(v, ':'); i >= 0 {
			e, v = v[:i], v[i+1:]
		}
		if i := strings.IndexByte(v, '-'); i >= 0 {
			v, r = v[:i], v[i+1:]
		}
	}
	p := ""
	if pre {
		p = "1"
	}
	return []string{d.Name, fs, e, v, r, p}
}

func isPrimaryFile(p string) bool {
	return strings.HasPrefix(p, "/etc/") || p == "/usr/lib/sendmail" || strings.Contains(p, "bin/")
}

func fileType(f rpmheader.File) string {
	switch {
	case f.Mode&0o170000 == 0o040000:
		return "dir"
	case f.Flags&0x40 != 0:
		return "ghost"
	}
	return ""
}

func createrepoDeps(p *rpmheader.Package) map[string][][]string {
	out := map[string][][]string{}
	add := func(kind string, e []string) {
		if e[0] != "" {
			out[kind] = append(out[kind], e)
		}
	}
	files := map[string]bool{}
	for _, f := range p.Files {
		files[f.Path] = true
	}
	provided := map[string]bool{}
	for _, d := range p.Provides {
		provided[d.Name+flagString(d.Flags)+d.Version] = true
		add("provides", depEntry(d, false))
	}
	for kind, deps := range map[string][]rpmheader.Dependency{"conflicts": p.Conflicts, "obsoletes": p.Obsoletes} {
		for _, d := range deps {
			add(kind, depEntry(d, false))
		}
	}
	seen := map[string][]string{}
	var libc []string
	for _, d := range p.Requires {
		switch {
		case strings.HasPrefix(d.Name, "rpmlib("):
			continue
		case strings.HasPrefix(d.Name, "/") && files[d.Name] && isPrimaryFile(d.Name):
			continue
		case provided[d.Name+flagString(d.Flags)+d.Version]:
			continue
		}
		pre := d.Flags&sensePre != 0
		key := []string{flagString(d.Flags), d.Version, strconv.FormatBool(pre)}
		if prev, ok := seen[d.Name]; ok && slices.Equal(prev, key) {
			continue
		}
		if d.Flags&senseMissingOK != 0 {
			add("recommends", depEntry(d, false))
			continue
		}
		if strings.HasPrefix(d.Name, "libc.so.6") {
			if libc == nil {
				libc = depEntry(d, pre)
			}
			continue
		}
		add("requires", depEntry(d, pre))
		seen[d.Name] = key
	}
	if libc != nil {
		add("requires", libc)
	}
	for kind, deps := range map[string][]rpmheader.Dependency{"suggests": p.Suggests, "enhances": p.Enhances, "recommends": p.Recommends, "supplements": p.Supplements} {
		for _, d := range deps {
			add(kind, depEntry(d, false))
		}
	}
	return out
}

// createrepoChangelog: first 10 entries, author trailing spaces stripped,
// reversed, equal consecutive times bumped (parsehdr.c:617-671).
func createrepoChangelog(entries []rpmheader.ChangelogEntry) []rpmheader.ChangelogEntry {
	if len(entries) > 10 {
		entries = entries[:10]
	}
	var out []rpmheader.ChangelogEntry
	var last int64
	for _, c := range entries {
		c.Author = strings.TrimRight(c.Author, " ")
		out = append([]rpmheader.ChangelogEntry{c}, out...)
		if last == c.Time {
			tt := c.Time
			for i := 1; i < len(out) && out[i].Time == tt; i++ {
				out[i].Time++
				tt++
			}
		} else {
			last = c.Time
		}
	}
	return out
}

func readKeyring(t *testing.T) openpgp.EntityList {
	t.Helper()
	f, err := os.Open("testdata/keys.asc")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	kr, err := openpgp.ReadArmoredKeyRing(f)
	if err != nil {
		t.Fatal(err)
	}
	return kr
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata/rpms", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

const (
	rsaKey = 0x59109CDE95CD8624
	edKey  = 0x8A995944672982F3
)

func TestSignatures_KeyIDAndAlgorithm(t *testing.T) {
	for _, tc := range []struct {
		fixture string
		tags    []int
		key     uint64
		algo    packet.PublicKeyAlgorithm
	}{
		{"v4-rsa-hdr.vfy-rich-2.5_git1-7.fc44.noarch.rpm", []int{rpmheader.TagRSA}, rsaKey, packet.PubKeyAlgoRSA},
		{"v4-ed-hdr.vfy-rich-2.5_git1-7.fc44.noarch.rpm", []int{rpmheader.TagDSA}, edKey, packet.PubKeyAlgoEdDSA},
		{"v4-rsa-v3payload.vfy-rich-2.5_git1-7.fc44.noarch.rpm", []int{rpmheader.TagRSA, rpmheader.TagPGP}, rsaKey, packet.PubKeyAlgoRSA},
		{"v4-rsa-plusv6.vfy-rich-2.5_git1-7.fc44.noarch.rpm", []int{rpmheader.TagRSA, rpmheader.TagOpenPGP}, rsaKey, packet.PubKeyAlgoRSA},
		{"v6-rsa.vfy-rich-2.5_git1-7.fc44.noarch.rpm", []int{rpmheader.TagOpenPGP}, rsaKey, packet.PubKeyAlgoRSA},
		{"v6-ed.vfy-rich-2.5_git1-7.fc44.noarch.rpm", []int{rpmheader.TagOpenPGP}, edKey, packet.PubKeyAlgoEdDSA},
		{"v6-rsa-plusv4.vfy-rich-2.5_git1-7.fc44.noarch.rpm", []int{rpmheader.TagRSA, rpmheader.TagOpenPGP}, rsaKey, packet.PubKeyAlgoRSA},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			p, err := parse(readFixture(t, tc.fixture))
			if err != nil {
				t.Fatal(err)
			}
			var tags []int
			for _, s := range p.Signatures {
				tags = append(tags, s.Tag)
				if s.Err != nil || s.KeyID != tc.key || s.Algorithm != tc.algo {
					t.Errorf("tag %d: key %016X algo %d err %v", s.Tag, s.KeyID, s.Algorithm, s.Err)
				}
			}
			if !slices.Equal(tags, tc.tags) {
				t.Errorf("signature tags %v, want %v", tags, tc.tags)
			}
		})
	}
}

func TestVerify_SignedFixtures(t *testing.T) {
	kr := readKeyring(t)
	for _, name := range []string{
		"v4-rsa-hdr.vfy-rich-2.5_git1-7.fc44.noarch.rpm",
		"v4-ed-hdr.vfy-rich-2.5_git1-7.fc44.noarch.rpm",
		"v4-rsa-v3payload.vfy-rich-2.5_git1-7.fc44.noarch.rpm",
		"v4-rsa-plusv6.vfy-rich-2.5_git1-7.fc44.noarch.rpm",
		"v6-rsa.vfy-rich-2.5_git1-7.fc44.noarch.rpm",
		"v6-ed.vfy-rich-2.5_git1-7.fc44.noarch.rpm",
		"v6-rsa-plusv4.vfy-rich-2.5_git1-7.fc44.noarch.rpm",
	} {
		t.Run(name, func(t *testing.T) {
			b := readFixture(t, name)
			sigs, err := rpmheader.Verify(bytes.NewReader(b), int64(len(b)), kr)
			if err != nil {
				t.Fatalf("Verify: %v", err)
			}
			for _, s := range sigs {
				if s.Signer == nil {
					t.Errorf("tag %d verified without a signer", s.Tag)
				}
			}
		})
	}
}

func TestVerify_FailsClosed(t *testing.T) {
	kr := readKeyring(t)
	v6 := readFixture(t, "v6-rsa.vfy-rich-2.5_git1-7.fc44.noarch.rpm")
	verify := func(b []byte, kr openpgp.EntityList) error {
		_, err := rpmheader.Verify(bytes.NewReader(b), int64(len(b)), kr)
		return err
	}

	if err := verify(readFixture(t, "unsigned-v6.vfy-rich-2.5_git1-7.fc44.noarch.rpm"), kr); !errors.Is(err, rpmheader.ErrUnsigned) {
		t.Errorf("unsigned: %v, want ErrUnsigned", err)
	}
	if err := verify(v6, nil); !errors.Is(err, rpmheader.ErrSignature) {
		t.Errorf("unknown key: %v, want ErrSignature", err)
	}
	var onlyEd openpgp.EntityList
	for _, e := range kr {
		if e.PrimaryKey.KeyId == edKey {
			onlyEd = append(onlyEd, e)
		}
	}
	if err := verify(v6, onlyEd); !errors.Is(err, rpmheader.ErrSignature) {
		t.Errorf("other key only: %v, want ErrSignature", err)
	}

	// A corrupted OPENPGP signature (same length, so the headers still
	// parse) must not verify.
	p, err := parse(v6)
	if err != nil {
		t.Fatal(err)
	}
	enc := base64.StdEncoding.EncodeToString(p.Signatures[0].Raw)
	at := bytes.Index(v6, []byte(enc))
	if at < 0 {
		t.Fatal("OPENPGP signature not found in the file")
	}
	bad := slices.Clone(v6)
	pos := at + len(enc) - 8
	bad[pos] = map[bool]byte{true: 'B', false: 'A'}[bad[pos] == 'A']
	if err := verify(bad, kr); !errors.Is(err, rpmheader.ErrSignature) {
		t.Errorf("corrupted signature: %v, want ErrSignature", err)
	}

	// v3 signature packets (CentOS <= 7) don't parse: never treated as verified.
	if err := verify(readFixture(t, "cavtest.epel-release-7-5.noarch.rpm"), kr); !errors.Is(err, rpmheader.ErrSignature) {
		t.Errorf("v3 signature packet: %v, want ErrSignature", err)
	}
}

func FuzzParse(f *testing.F) {
	entries, _ := os.ReadDir("testdata/rpms")
	for _, ent := range entries {
		if b, err := os.ReadFile(filepath.Join("testdata/rpms", ent.Name())); err == nil && len(b) < 64<<10 {
			f.Add(b)
		}
	}
	for _, b := range rpmheadertest.Hostile() {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		p, err := parse(b)
		if err != nil && !errors.Is(err, rpmheader.ErrInvalid) {
			t.Fatalf("error not ErrInvalid: %v", err)
		}
		if err == nil && p.Name == "" {
			t.Fatal("accepted without a name")
		}
	})
}
