package gomod

import (
	"archive/zip"
	"crypto/rand"
	"fmt"
	"io"
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"golang.org/x/mod/sumdb"
	"golang.org/x/mod/sumdb/dirhash"
	"golang.org/x/mod/sumdb/note"

	"github.com/kurra-dev/kurra/internal/registry"
)

const (
	testModule  = "example.com/m"
	testVersion = "v1.0.0"
	testGoMod   = "module example.com/m\n\ngo 1.22\n"
)

// moduleZip writes a module archive holding the given files under the
// module@version prefix the go command expects.
func moduleZip(t *testing.T, dir string, files map[string]string) string {
	t.Helper()
	path := filepath.Join(dir, "m.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	for name, body := range files {
		fw, err := w.Create(testModule + "@" + testVersion + "/" + name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fw.Write([]byte(body))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	return path
}

func goModFile(t *testing.T, dir, body string) string {
	t.Helper()
	path := filepath.Join(dir, "go.mod")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

var goodFiles = map[string]string{"go.mod": testGoMod, "a.go": "package m\n"}

// testDB is a real checksum database server, signing with its own key, that
// knows the hashes of the good module.
type testDB struct {
	srv     *httptest.Server
	vkey    string
	lookups atomic.Int32
	db      *ChecksumDB
}

func newTestDB(t *testing.T, goodZip, goodMod string) *testDB {
	t.Helper()
	skey, vkey, err := note.GenerateKey(rand.Reader, "test.sumdb")
	if err != nil {
		t.Fatal(err)
	}
	zipHash, err := dirhash.HashZip(goodZip, dirhash.Hash1)
	if err != nil {
		t.Fatal(err)
	}
	modHash, err := dirhash.Hash1([]string{"go.mod"}, func(string) (io.ReadCloser, error) { return os.Open(goodMod) })
	if err != nil {
		t.Fatal(err)
	}
	td := &testDB{vkey: vkey}
	gosum := func(path, vers string) ([]byte, error) {
		td.lookups.Add(1)
		if path != testModule || vers != testVersion {
			return nil, fs.ErrNotExist
		}
		return fmt.Appendf(nil, "%s %s %s\n%s %s/go.mod %s\n", path, vers, zipHash, path, vers, modHash), nil
	}
	td.srv = httptest.NewServer(sumdb.NewServer(sumdb.NewTestServer(skey, gosum)))
	t.Cleanup(td.srv.Close)
	td.db = NewChecksumDB(td.srv.URL, vkey, td.srv.Client())
	return td
}

func TestChecksumDB_VerifiesAModuleZipAndItsGoMod(t *testing.T) {
	dir := t.TempDir()
	zipPath := moduleZip(t, dir, goodFiles)
	modPath := goModFile(t, dir, testGoMod)
	td := newTestDB(t, zipPath, modPath)

	v := td.db.Verify(testModule, testVersion, false, zipPath)
	if v.State != registry.VerificationVerified || v.Scheme != registry.SchemeChecksumDatabase || v.KeyID != "test.sumdb" {
		t.Fatalf("zip = %+v", v)
	}
	v = td.db.Verify(testModule, testVersion, true, modPath)
	if v.State != registry.VerificationVerified {
		t.Fatalf("go.mod = %+v", v)
	}
}

// A proxy that serves bytes the log never saw is the attack the database exists
// to catch.
func TestChecksumDB_RejectsBytesTheLogNeverSaw(t *testing.T) {
	dir := t.TempDir()
	zipPath := moduleZip(t, dir, goodFiles)
	modPath := goModFile(t, dir, testGoMod)
	td := newTestDB(t, zipPath, modPath)

	other := t.TempDir()
	tampered := moduleZip(t, other, map[string]string{"go.mod": testGoMod, "a.go": "package m\n\nfunc init() { exfiltrate() }\n"})
	// The log names another hash for this version: definitive, so the file is
	// refused whatever a tenant's policy says.
	if v := td.db.Verify(testModule, testVersion, false, tampered); v.State != registry.VerificationInvalid || v.Reason == "" || !v.Definitive {
		t.Fatalf("tampered zip = %+v, want invalid and definitive, with a reason", v)
	}
	if v := td.db.Verify(testModule, testVersion, true, goModFile(t, other, "module example.com/m\n\nrequire evil.example/x v1.0.0\n")); v.State != registry.VerificationInvalid || !v.Definitive {
		t.Fatalf("tampered go.mod = %+v, want invalid and definitive", v)
	}
	// The same bytes the log recorded are not refused.
	if v := td.db.Verify(testModule, testVersion, false, zipPath); v.State != registry.VerificationVerified || v.Definitive {
		t.Fatalf("good zip = %+v", v)
	}
}

func TestChecksumDB_NotAZipIsInvalidNotAnError(t *testing.T) {
	dir := t.TempDir()
	zipPath := moduleZip(t, dir, goodFiles)
	td := newTestDB(t, zipPath, goModFile(t, dir, testGoMod))
	junk := filepath.Join(dir, "junk.zip")
	if err := os.WriteFile(junk, []byte("not a zip"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The log has a hash for this version, so a file that cannot be hashed is not
	// the module it hashed.
	if v := td.db.Verify(testModule, testVersion, false, junk); v.State != registry.VerificationInvalid || !v.Definitive {
		t.Fatalf("junk = %+v, want invalid and definitive", v)
	}
}

func TestChecksumDB_UnknownModuleAndUnreachableDatabaseAreUnverifiable(t *testing.T) {
	dir := t.TempDir()
	zipPath := moduleZip(t, dir, goodFiles)
	td := newTestDB(t, zipPath, goModFile(t, dir, testGoMod))

	v := td.db.Verify("example.com/unknown", testVersion, false, zipPath)
	if v.State != registry.VerificationUnverifiable || v.Reason == "" {
		t.Fatalf("unknown module = %+v, want unverifiable", v)
	}

	td.srv.Close()
	fresh := NewChecksumDB(td.srv.URL, td.vkey, td.srv.Client())
	v = fresh.Verify(testModule, testVersion, false, zipPath)
	if v.State != registry.VerificationUnverifiable {
		t.Fatalf("unreachable = %+v, want unverifiable, not a verdict on the file", v)
	}
}

// A database signing with a key we did not pin is not our database.
func TestChecksumDB_RefusesATreeSignedByAnotherKey(t *testing.T) {
	dir := t.TempDir()
	zipPath := moduleZip(t, dir, goodFiles)
	td := newTestDB(t, zipPath, goModFile(t, dir, testGoMod))

	_, otherKey, err := note.GenerateKey(rand.Reader, "test.sumdb")
	if err != nil {
		t.Fatal(err)
	}
	impostor := NewChecksumDB(td.srv.URL, otherKey, td.srv.Client())
	// Invalid, a security signal and not an outage; but it says nothing about the
	// file, which is not refused for it.
	if v := impostor.Verify(testModule, testVersion, false, zipPath); v.State != registry.VerificationInvalid || v.Definitive {
		t.Fatalf("a log signed by an unpinned key = %+v, want invalid and not definitive", v)
	}
}

func TestChecksumDB_SecondLookupOfTheSameModuleIsServedFromMemory(t *testing.T) {
	dir := t.TempDir()
	zipPath := moduleZip(t, dir, goodFiles)
	modPath := goModFile(t, dir, testGoMod)
	td := newTestDB(t, zipPath, modPath)

	td.db.Verify(testModule, testVersion, false, zipPath)
	first := td.lookups.Load()
	td.db.Verify(testModule, testVersion, false, zipPath)
	td.db.Verify(testModule, testVersion, true, modPath)
	if got := td.lookups.Load(); got != first {
		t.Fatalf("the log was asked %d more times for a module it had already answered", got-first)
	}
}

func TestAdapter_VerifiesContent(t *testing.T) {
	a := &Adapter{}
	for _, tc := range []struct {
		path, version string
		want          bool
	}{
		{"zip", testVersion, true},
		{"mod", testVersion, true},
		{"info", testVersion, false},
		{"zip", "", false},
	} {
		if got := a.VerifiesContent(registry.Artifact{Ecosystem: "go", Name: testModule, Version: tc.version, Path: tc.path}); got != tc.want {
			t.Errorf("VerifiesContent(%s, %q) = %v, want %v", tc.path, tc.version, got, tc.want)
		}
	}
}

func TestAdapter_VerifyContent(t *testing.T) {
	dir := t.TempDir()
	zipPath := moduleZip(t, dir, goodFiles)
	td := newTestDB(t, zipPath, goModFile(t, dir, testGoMod))
	art := registry.Artifact{Ecosystem: "go", Name: testModule, Version: testVersion, Path: "zip"}

	// A mirror of the public proxy is judged against the database.
	a := &Adapter{Upstream: "https://proxy.golang.org", ChecksumDB: td.db}
	if v := a.VerifyContent(t.Context(), art, registry.ContentFile{Path: zipPath}); v.State != registry.VerificationVerified {
		t.Fatalf("verify = %+v", v)
	}

	// A private upstream's modules are not in the public database, and asking
	// would send their names to a third party: no lookup is made.
	before := td.lookups.Load()
	private := &Adapter{Upstream: "https://goproxy.internal.example"}
	if v := private.VerifyContent(t.Context(), art, registry.ContentFile{Path: zipPath}); v.State != registry.VerificationNotApplicable || v.Scheme != registry.SchemeChecksumDatabase {
		t.Fatalf("private = %+v, want not applicable", v)
	}
	if td.lookups.Load() != before {
		t.Fatal("a private upstream's module name reached the database")
	}
}

func TestAdapter_VerifyContentUnescapesTheModulePath(t *testing.T) {
	dir := t.TempDir()
	zipPath := moduleZip(t, dir, goodFiles)
	td := newTestDB(t, zipPath, goModFile(t, dir, testGoMod))
	a := &Adapter{ChecksumDB: td.db}

	// The go command sends an uppercase letter as "!" and the lowercase one;
	// the database is asked about the real name.
	art := registry.Artifact{Ecosystem: "go", Name: "example.com/!m", Version: testVersion, Path: "zip"}
	v := a.VerifyContent(t.Context(), art, registry.ContentFile{Path: zipPath})
	if v.State != registry.VerificationUnverifiable {
		t.Fatalf("verify = %+v: example.com/M is not the module the log knows", v)
	}
	art.Name = "example.com/m"
	if v := a.VerifyContent(t.Context(), art, registry.ContentFile{Path: zipPath}); v.State != registry.VerificationVerified {
		t.Fatalf("verify = %+v", v)
	}
	// The module's own mixed-case spelling is the same module as its escaped
	// one: the database is asked, not refused as an invalid path.
	art.Name = "example.com/M"
	if v := a.VerifyContent(t.Context(), art, registry.ContentFile{Path: zipPath}); v.State != registry.VerificationUnverifiable || v.Reason == "the module path is not valid" {
		t.Fatalf("verify = %+v: example.com/M is a valid path the log does not know", v)
	}
	art.Name = "example.com/!!bad"
	if v := a.VerifyContent(t.Context(), art, registry.ContentFile{Path: zipPath}); v.State != registry.VerificationUnverifiable {
		t.Fatalf("verify = %+v, want an unusable path to be unverifiable", v)
	}
}

func TestIsPublicProxy(t *testing.T) {
	for upstream, want := range map[string]bool{
		"https://proxy.golang.org":      true,
		"https://PROXY.golang.org/":     true,
		"http://proxy.golang.org":       false,
		"https://proxy.golang.org.evil": false,
		"https://goproxy.internal":      false,
		"":                              false,
	} {
		if got := isPublicProxy(upstream); got != want {
			t.Errorf("isPublicProxy(%q) = %v, want %v", upstream, got, want)
		}
	}
}
