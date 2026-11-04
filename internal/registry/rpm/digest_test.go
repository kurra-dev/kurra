package rpm

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

const (
	digestRPMPath  = "Packages/h/hello-1.0-1.x86_64.rpm"
	digestRPMBytes = "pretend rpm contents"
)

func hexSHA256(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func hexSHA512(s string) string { h := sha512.Sum512([]byte(s)); return hex.EncodeToString(h[:]) }

// digestRepo is a repository serving primary (the stored primary file), with a
// repomd.xml whose entry for it carries the <checksum> element repomdSum gives
// for the stored bytes (nil: none). status, when set, is what every request
// answers.
type digestRepo struct {
	status    int
	primary   []byte
	repomdSum func(stored []byte) string // the <checksum> element of the primary entry
}

func (d *digestRepo) adapter(t *testing.T) *Adapter {
	t.Helper()
	t.Cleanup(registry.ForgetIndexMemos)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if d.status != 0 {
			w.WriteHeader(d.status)
			return
		}
		switch r.URL.Path {
		case "/repo/repodata/repomd.xml":
			sum := ""
			if d.repomdSum != nil {
				sum = d.repomdSum(d.primary)
			}
			_, _ = fmt.Fprintf(w, `<repomd xmlns="http://linux.duke.edu/metadata/repo"><data type="primary">%s<location href="repodata/primary.xml.gz"/></data></repomd>`, sum)
		case "/repo/repodata/primary.xml.gz":
			_, _ = w.Write(d.primary)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	// Each test has an upstream of its own: what the package remembers of a
	// repository is keyed by it.
	return NewForUpstream(srv.URL+"/repo", srv.Client())
}

func primaryXMLWith(t *testing.T, packages ...string) []byte {
	t.Helper()
	return gzipped(t, `<?xml version="1.0"?><metadata xmlns="http://linux.duke.edu/metadata/common">`+strings.Join(packages, "")+`</metadata>`)
}

func pkgXML(location, checksumElem string) string {
	return fmt.Sprintf(`<package type="rpm"><name>hello</name>%s<time file="1720000000"/><location href="%s"/></package>`, checksumElem, location)
}

func sha256Elem(v string) string { return `<checksum type="sha256" pkgid="YES">` + v + `</checksum>` }

func storedSHA256(stored []byte) string {
	return `<checksum type="sha256">` + hex.EncodeToString(func() []byte { h := sha256.Sum256(stored); return h[:] }()) + `</checksum>`
}

func helloRPM() registry.Artifact {
	return registry.Artifact{Ecosystem: "rpm", Name: "hello", Path: digestRPMPath}
}

func TestLooksUpDigest(t *testing.T) {
	a := New("https://rpm.example/repo")
	for path, want := range map[string]bool{
		digestRPMPath:                         true,
		"Packages/h/hello-1.0-1.src.rpm":      true,
		"repodata/repomd.xml":                 false,
		"repodata/abc-primary.xml.gz":         false,
		"Packages/h/../../hello-1.0-1.x.rpm":  false,
		"Packages/h/hello-1.0-1.x86_64.rpm.x": false,
	} {
		if got := a.LooksUpDigest(registry.Artifact{Path: path}); got != want {
			t.Errorf("LooksUpDigest(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestLookupDigests_TheChecksumThePrimaryMetadataLists(t *testing.T) {
	for name, tc := range map[string]struct {
		elem             string
		want256, want512 string
	}{
		"sha256": {sha256Elem(hexSHA256(digestRPMBytes)), hexSHA256(digestRPMBytes), ""},
		"sha512": {`<checksum type="sha512" pkgid="YES">` + hexSHA512(digestRPMBytes) + `</checksum>`, "", hexSHA512(digestRPMBytes)},
	} {
		t.Run(name, func(t *testing.T) {
			d := &digestRepo{primary: primaryXMLWith(t, pkgXML(digestRPMPath, tc.elem)), repomdSum: storedSHA256}
			s256, s512, err := d.adapter(t).LookupDigests(context.Background(), helloRPM(), nil)
			if err != nil || s256 != tc.want256 || s512 != tc.want512 {
				t.Fatalf("= %q, %q, %v, want %q, %q", s256, s512, err, tc.want256, tc.want512)
			}
		})
	}
}

// What the repository does not state in a form the cache can hold is no digest,
// and not an error.
func TestLookupDigests_NothingUsableListedIsNotAnError(t *testing.T) {
	for name, tc := range map[string]struct {
		pkg string
	}{
		"the package is not listed": {pkgXML("Packages/o/other-1-1.noarch.rpm", sha256Elem(hexSHA256("x")))},
		"sha1":                      {pkgXML(digestRPMPath, `<checksum type="sha" pkgid="YES">`+strings.Repeat("a", 40)+`</checksum>`)},
		"md5":                       {pkgXML(digestRPMPath, `<checksum type="md5" pkgid="YES">`+strings.Repeat("a", 32)+`</checksum>`)},
		"no checksum":               {pkgXML(digestRPMPath, "")},
		"not hex":                   {pkgXML(digestRPMPath, sha256Elem(strings.Repeat("z", 64)))},
		"the wrong length":          {pkgXML(digestRPMPath, sha256Elem("abcd"))},
	} {
		t.Run(name, func(t *testing.T) {
			d := &digestRepo{primary: primaryXMLWith(t, tc.pkg), repomdSum: storedSHA256}
			s256, s512, err := d.adapter(t).LookupDigests(context.Background(), helloRPM(), nil)
			if err != nil || s256 != "" || s512 != "" {
				t.Errorf("= %q, %q, %v, want no digest and no error", s256, s512, err)
			}
		})
	}
}

// A primary file that is not the one repomd.xml lists vouches for nothing: a
// corrupted download, or a repository caught mid-sync.
func TestLookupDigests_PrimaryThatIsNotTheListedFileHasNoDigest(t *testing.T) {
	d := &digestRepo{
		primary:   primaryXMLWith(t, pkgXML(digestRPMPath, sha256Elem(hexSHA256(digestRPMBytes)))),
		repomdSum: func([]byte) string { return storedSHA256([]byte("some other primary file")) },
	}
	s256, s512, err := d.adapter(t).LookupDigests(context.Background(), helloRPM(), nil)
	if err != nil || s256 != "" || s512 != "" {
		t.Errorf("= %q, %q, %v, want no digest and no error", s256, s512, err)
	}
}

// A repomd.xml that lists no checksum for the primary file (or one the cache
// does not hold a file to) leaves the primary file unchecked, and its listing
// is still used.
func TestLookupDigests_RepomdWithNoUsableChecksumStillListsPackages(t *testing.T) {
	for name, sum := range map[string]func([]byte) string{
		"none": nil,
		"sha1": func([]byte) string { return `<checksum type="sha">` + strings.Repeat("a", 40) + `</checksum>` },
	} {
		t.Run(name, func(t *testing.T) {
			d := &digestRepo{primary: primaryXMLWith(t, pkgXML(digestRPMPath, sha256Elem(hexSHA256(digestRPMBytes)))), repomdSum: sum}
			s256, _, err := d.adapter(t).LookupDigests(context.Background(), helloRPM(), nil)
			if err != nil || s256 != hexSHA256(digestRPMBytes) {
				t.Errorf("= %q, %v", s256, err)
			}
		})
	}
}

// Metadata that could not be read is an error, so a package is not stored
// unchecked because the repository was failing when it was asked for.
func TestLookupDigests_AFailingRepositoryIsAnError(t *testing.T) {
	for _, status := range []int{http.StatusInternalServerError, http.StatusTooManyRequests, http.StatusNotFound} {
		d := &digestRepo{status: status}
		if _, _, err := d.adapter(t).LookupDigests(context.Background(), helloRPM(), nil); err == nil {
			t.Errorf("status %d: want an error", status)
		}
	}
}

// The age check and the digest lookup share one read of the metadata.
func TestLookupDigests_SharesTheMetadataWithTheAgeCheck(t *testing.T) {
	hits := 0
	d := &digestRepo{primary: primaryXMLWith(t, pkgXML(digestRPMPath, sha256Elem(hexSHA256(digestRPMBytes)))), repomdSum: storedSHA256}
	t.Cleanup(registry.ForgetIndexMemos)
	counting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		switch r.URL.Path {
		case "/repo/repodata/repomd.xml":
			_, _ = fmt.Fprintf(w, `<repomd xmlns="http://linux.duke.edu/metadata/repo"><data type="primary">%s<location href="repodata/primary.xml.gz"/></data></repomd>`, storedSHA256(d.primary))
		case "/repo/repodata/primary.xml.gz":
			_, _ = w.Write(d.primary)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(counting.Close)
	a := NewForUpstream(counting.URL+"/repo", counting.Client())

	if _, err := a.ReleaseTimes(context.Background(), helloRPM(), nil); err != nil {
		t.Fatal(err)
	}
	before := hits
	if s256, _, err := a.LookupDigests(context.Background(), helloRPM(), nil); err != nil || s256 == "" {
		t.Fatalf("= %q, %v", s256, err)
	}
	if hits != before {
		t.Errorf("%d more requests for the digest after the age check, want none", hits-before)
	}
}
