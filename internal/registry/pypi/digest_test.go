package pypi

import (
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

const (
	sum256 = "1111111111111111111111111111111111111111111111111111111111111111"
	sum512 = "22222222222222222222222222222222222222222222222222222222222222222222222222222222222222222222222222222222222222222222222222222222"
	sumMD  = "3333333333333333333333333333333333333333333333333333333333333333"
)

const jsonIndex = `{"meta":{"api-version":"1.1"},"name":"foo","files":[
 {"filename":"foo-1.0-py3-none-any.whl","url":"https://files.example.org/packages/aa/foo-1.0-py3-none-any.whl",
  "hashes":{"sha256":"` + sum256 + `","sha512":"` + sum512 + `","md5":"ignored"},"core-metadata":{"sha256":"` + sumMD + `"}},
 {"filename":"foo-0.9.tar.gz","url":"/local/foo-0.9.tar.gz","hashes":{"sha256":"` + sum256 + `"}},
 {"filename":"foo-0.8.tar.gz","url":"https://files.example.org/packages/aa/foo-0.8.tar.gz","hashes":{}},
 {"filename":"foo-0.7.tar.gz","url":"https://files.example.org/packages/aa/foo-0.7.tar.gz","hashes":{"sha1":"only-sha1"},"core-metadata":true}
]}`

const htmlIndex = `<!DOCTYPE html><html><body>
<a href="https://files.example.org/packages/aa/foo-1.0-py3-none-any.whl#sha256=` + sum256 + `" data-dist-info-metadata="sha256=` + sumMD + `">foo-1.0-py3-none-any.whl</a><br/>
<a href="https://files.example.org/packages/aa/foo-0.8.tar.gz">foo-0.8.tar.gz</a><br/>
</body></html>`

func newDigestAdapter() *Adapter { return NewForUpstream("https://pypi.example.org", nil) }

func fileArt(path string) registry.Artifact {
	return registry.Artifact{Ecosystem: "pypi", Name: "foo", Path: path}
}

func TestExpectedDigests(t *testing.T) {
	a := newDigestAdapter()
	for _, tc := range []struct {
		name    string
		path    string
		body    string
		want256 string
		want512 string
	}{
		{name: "json file with both hashes", path: "https://files.example.org/packages/aa/foo-1.0-py3-none-any.whl", body: jsonIndex, want256: sum256, want512: sum512},
		{name: "json metadata file", path: "https://files.example.org/packages/aa/foo-1.0-py3-none-any.whl.metadata", body: jsonIndex, want256: sumMD},
		{name: "json file on the index host, relative url", path: "https://pypi.example.org/local/foo-0.9.tar.gz", body: jsonIndex, want256: sum256},
		{name: "json file with no hashes", path: "https://files.example.org/packages/aa/foo-0.8.tar.gz", body: jsonIndex},
		{name: "json file with only a hash the cache does not check", path: "https://files.example.org/packages/aa/foo-0.7.tar.gz", body: jsonIndex},
		{name: "json metadata file whose hash is not stated", path: "https://files.example.org/packages/aa/foo-0.7.tar.gz.metadata", body: jsonIndex},
		{name: "file the index does not list", path: "https://files.example.org/packages/aa/foo-2.0.tar.gz", body: jsonIndex},
		{name: "file on a host the index does not list it on", path: "https://elsewhere.example.org/packages/aa/foo-1.0-py3-none-any.whl", body: jsonIndex},
		{name: "html file", path: "https://files.example.org/packages/aa/foo-1.0-py3-none-any.whl", body: htmlIndex, want256: sum256},
		{name: "html metadata file", path: "https://files.example.org/packages/aa/foo-1.0-py3-none-any.whl.metadata", body: htmlIndex, want256: sumMD},
		{name: "html file with no hash", path: "https://files.example.org/packages/aa/foo-0.8.tar.gz", body: htmlIndex},
		{name: "unparseable index", path: "https://files.example.org/packages/aa/foo-1.0-py3-none-any.whl", body: `{"files": 3}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			art := fileArt(artifactPath(tc.path))
			got256, got512 := a.ExpectedDigests(art, []byte(tc.body))
			if got256 != tc.want256 || got512 != tc.want512 {
				t.Fatalf("ExpectedDigests = (%q, %q), want (%q, %q)", got256, got512, tc.want256, tc.want512)
			}
		})
	}
}

const listingIndex = `{"meta":{"api-version":"1.1"},"name":"foo","files":[
 {"filename":"foo-1.0.tar.gz","url":"https://files.example.org/packages/aa/foo-1.0.tar.gz","hashes":{"sha256":"` + sum256 + `"},"gpg-sig":true,"core-metadata":{"sha256":"` + sumMD + `"}},
 {"filename":"foo-0.9.tar.gz","url":"https://files.example.org/packages/aa/foo-0.9.tar.gz","hashes":{"sha256":"` + sum256 + `"},"gpg-sig":false,"core-metadata":false},
 {"filename":"foo-0.8.tar.gz","url":"https://files.example.org/packages/aa/foo-0.8.tar.gz","hashes":{"sha256":"` + sum256 + `"},"core-metadata":true},
 {"filename":"foo-0.7.tar.gz","url":"https://files.example.org/packages/aa/foo-0.7.tar.gz"},
 {"filename":"foo-0.7.tar.gz","url":"https://files.example.org/packages/aa/foo-0.7.tar.gz","hashes":{"sha256":"` + sum256 + `"}},
 {"filename":"foo-0.6.tar.gz","url":"https://files.example.org//packages/bb/foo-0.6.tar.gz","hashes":{"sha256":"` + sum256 + `"}},
 {"filename":"foo-0.5.tar.gz","url":"https://files.example.org:443/packages/aa/foo-0.5.tar.gz","hashes":{"sha256":"` + sum256 + `"}}
]}`

func TestListedDigests(t *testing.T) {
	a := newDigestAdapter()
	const base = "https://files.example.org/packages/aa/"
	for _, tc := range []struct {
		name   string
		path   string
		body   string
		listed bool
		want   string
	}{
		{"exact path", base + "foo-1.0.tar.gz", listingIndex, true, sum256},
		{"exact path in html", "https://files.example.org/packages/aa/foo-0.8.tar.gz", htmlIndex, true, ""},
		{"double slash is another path", "https://files.example.org//packages/aa/foo-1.0.tar.gz", listingIndex, false, ""},
		{"semicolon suffix", base + "foo-1.0.tar.gz;x", listingIndex, false, ""},
		{"trailing dot in host", "https://files.example.org./packages/aa/foo-1.0.tar.gz", listingIndex, false, ""},
		{"path case is exact", base + "Foo-1.0.tar.gz", listingIndex, false, ""},
		{"other scheme", "http://files.example.org/packages/aa/foo-1.0.tar.gz", listingIndex, false, ""},
		{"explicit default port the index does not carry", "https://files.example.org:443/packages/aa/foo-1.0.tar.gz", listingIndex, false, ""},
		{"explicit port the index carries", "https://files.example.org:443/packages/aa/foo-0.5.tar.gz", listingIndex, true, sum256},
		{"host case folds", "https://FILES.example.org/packages/aa/foo-1.0.tar.gz", listingIndex, true, sum256},
		{"index lists a double slash itself", "https://files.example.org//packages/bb/foo-0.6.tar.gz", listingIndex, true, sum256},
		{"the canonical form of a listed double slash is not listed", "https://files.example.org/packages/bb/foo-0.6.tar.gz", listingIndex, false, ""},
		{"metadata advertised with a hash", base + "foo-1.0.tar.gz.metadata", listingIndex, true, sumMD},
		{"metadata advertised without a hash", base + "foo-0.8.tar.gz.metadata", listingIndex, true, ""},
		{"metadata stated false", base + "foo-0.9.tar.gz.metadata", listingIndex, false, ""},
		{"metadata not stated", base + "foo-0.7.tar.gz.metadata", listingIndex, false, ""},
		{"signature stated", base + "foo-1.0.tar.gz.asc", listingIndex, true, ""},
		{"signature stated false", base + "foo-0.9.tar.gz.asc", listingIndex, false, ""},
		{"signature not stated", base + "foo-0.8.tar.gz.asc", listingIndex, false, ""},
		{"duplicate entry where only the second has a hash", base + "foo-0.7.tar.gz", listingIndex, true, sum256},
		{"unparseable body", base + "foo-1.0.tar.gz", `{"files": 3}`, false, ""},
		{"not a file path", "ftp/files.example.org/packages/aa/foo-1.0.tar.gz", listingIndex, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got256, _, listed := a.ListedDigests(fileArt(artifactPath(tc.path)), []byte(tc.body))
			if listed != tc.listed || got256 != tc.want {
				t.Fatalf("ListedDigests = (%q, listed=%v), want (%q, listed=%v)", got256, listed, tc.want, tc.listed)
			}
			e256, e512 := a.ExpectedDigests(fileArt(artifactPath(tc.path)), []byte(tc.body))
			g256, g512, _ := a.ListedDigests(fileArt(artifactPath(tc.path)), []byte(tc.body))
			if e256 != g256 || e512 != g512 {
				t.Fatalf("ExpectedDigests = (%q, %q), ListedDigests = (%q, %q)", e256, e512, g256, g512)
			}
		})
	}
}

func TestExpectedDigests_LowercasesTheStatedHash(t *testing.T) {
	body := `{"files":[{"filename":"foo-1.0.tar.gz","url":"https://files.example.org/p/foo-1.0.tar.gz","hashes":{"sha256":"ABCDEF"}}]}`
	got, _ := newDigestAdapter().ExpectedDigests(fileArt(artifactPath("https://files.example.org/p/foo-1.0.tar.gz")), []byte(body))
	if got != "abcdef" {
		t.Fatalf("sha256 = %q, want it lowercased", got)
	}
}

func TestDigestMetadata(t *testing.T) {
	a := newDigestAdapter()

	file := registry.Artifact{
		Ecosystem: "pypi", Name: "foo", RegistryID: "reg-1", UpstreamCredentialID: "cred-1",
		Path: artifactPath("https://files.example.org/packages/aa/foo-1.0.tar.gz"), StorageKey: "mirrors/reg-1/pypi/foo",
		ExpectedSHA256: "stale",
	}
	meta, ok := a.DigestMetadata(file)
	if !ok {
		t.Fatal("a package file has no metadata document")
	}
	want := registry.Artifact{Ecosystem: "pypi", Name: "foo", RegistryID: "reg-1", UpstreamCredentialID: "cred-1"}
	if meta != want {
		t.Fatalf("metadata = %+v, want the project's index %+v", meta, want)
	}

	for _, path := range []string{"", "ftp/files.example.org/foo.tar.gz", "https/files.example.org", "https//foo.tar.gz"} {
		if _, ok := a.DigestMetadata(fileArt(path)); ok {
			t.Errorf("path %q is not a package file but has a digest document", path)
		}
	}
}

// artifactPath is the artifact path of the file at rawURL: "<scheme>/<host>/<path>".
func artifactPath(rawURL string) string {
	scheme, rest, _ := strings.Cut(rawURL, "://")
	return scheme + "/" + rest
}
