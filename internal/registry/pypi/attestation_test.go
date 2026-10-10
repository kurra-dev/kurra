package pypi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

const (
	pipWheel      = "pip-25.2-py3-none-any.whl"
	pipFixtures   = "../../pypihosted/testdata/"
	pipProvenance = "pip-25.2-pep740-provenance.json"
)

// pypiOrg serves the integrity API for a pip 25.2 wheel and counts requests.
type pypiOrg struct {
	srv    *httptest.Server
	status int
	body   []byte
	hits   atomic.Int32
	path   atomic.Value
}

func newPypiOrg(t *testing.T) *pypiOrg {
	t.Helper()
	prov, err := os.ReadFile(pipFixtures + pipProvenance)
	if err != nil {
		t.Fatal(err)
	}
	o := &pypiOrg{status: http.StatusOK, body: prov}
	o.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o.hits.Add(1)
		o.path.Store(r.URL.Path)
		if o.status != http.StatusOK {
			w.WriteHeader(o.status)
			return
		}
		_, _ = w.Write(o.body)
	}))
	t.Cleanup(o.srv.Close)
	return o
}

// adapter is a public-PyPI adapter whose requests land on o.
func (o *pypiOrg) adapter() *Adapter {
	target, _ := url.Parse(o.srv.URL)
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.URL.Scheme, r.URL.Host = target.Scheme, target.Host
		return http.DefaultTransport.RoundTrip(r)
	})}
	return NewForUpstream("https://pypi.org", client)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func wheelArt() registry.Artifact {
	return registry.Artifact{Ecosystem: "pypi", Name: "pip", Path: "https/files.pythonhosted.org/packages/aa/bb/" + pipWheel}
}

func wheelFile() registry.ContentFile {
	return registry.ContentFile{Path: pipFixtures + pipWheel}
}

// pip's own release, attested by the workflow that built it.
func TestVerifyContent_RealPipAttestation(t *testing.T) {
	o := newPypiOrg(t)
	v := o.adapter().VerifyContent(context.Background(), wheelArt(), wheelFile())
	if v.State != registry.VerificationVerified || v.Scheme != registry.SchemeAttestation {
		t.Fatalf("verify = %+v", v)
	}
	if !strings.Contains(v.KeyID, "pypa/pip") || !strings.Contains(v.KeyID, "release.yml") {
		t.Fatalf("publisher = %q, want pip's release workflow", v.KeyID)
	}
	if got := o.path.Load(); got != "/integrity/pip/25.2/"+pipWheel+"/provenance" {
		t.Fatalf("asked %v", got)
	}
}

// Genuine attestation, different bytes: the file is not what was attested.
func TestVerifyContent_ModifiedFileIsInvalid(t *testing.T) {
	b, err := os.ReadFile(pipFixtures + pipWheel)
	if err != nil {
		t.Fatal(err)
	}
	b[len(b)/2] ^= 0xFF
	p := filepath.Join(t.TempDir(), pipWheel)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	v := newPypiOrg(t).adapter().VerifyContent(context.Background(), wheelArt(), registry.ContentFile{Path: p})
	if v.State != registry.VerificationInvalid || v.Reason == "" {
		t.Fatalf("verify = %+v, want invalid", v)
	}
}

func TestVerifyContent_NoAttestationPublished(t *testing.T) {
	o := newPypiOrg(t)
	o.status = http.StatusNotFound
	if v := o.adapter().VerifyContent(context.Background(), wheelArt(), wheelFile()); v.State != registry.VerificationUnsigned {
		t.Fatalf("verify = %+v, want unsigned", v)
	}
	// A provenance document that lists no attestations says the same.
	o.status, o.body = http.StatusOK, []byte(`{"version":1,"attestation_bundles":[]}`)
	if v := o.adapter().VerifyContent(context.Background(), wheelArt(), wheelFile()); v.State != registry.VerificationUnsigned {
		t.Fatalf("empty = %+v, want unsigned", v)
	}
}

// An index that is down has not said the file is unattested.
func TestVerifyContent_IndexErrorIsNotAVerdict(t *testing.T) {
	for _, code := range []int{http.StatusInternalServerError, http.StatusTooManyRequests, http.StatusForbidden} {
		o := newPypiOrg(t)
		o.status = code
		if v := o.adapter().VerifyContent(context.Background(), wheelArt(), wheelFile()); v.State != registry.VerificationUnverifiable {
			t.Fatalf("status %d: verify = %+v", code, v)
		}
	}
	o := newPypiOrg(t)
	o.body = []byte("not json")
	if v := o.adapter().VerifyContent(context.Background(), wheelArt(), wheelFile()); v.State != registry.VerificationUnverifiable {
		t.Fatalf("garbled = %+v", v)
	}
}

// A private index's project names are never sent to PyPI.
func TestVerifyContent_OnlyThePublicIndexIsAsked(t *testing.T) {
	o := newPypiOrg(t)
	private := NewForUpstream(o.srv.URL, o.srv.Client())
	art := wheelArt()
	if private.VerifiesContent(art) {
		t.Fatal("a non-PyPI index is verified")
	}
	if v := private.VerifyContent(context.Background(), art, wheelFile()); v.State != registry.VerificationNotApplicable || o.hits.Load() != 0 {
		t.Fatalf("verify = %+v, requests = %d", v, o.hits.Load())
	}
}

func TestVerifiesContent(t *testing.T) {
	a := NewForUpstream("https://pypi.org/", nil)
	for path, want := range map[string]bool{
		"https/files.pythonhosted.org/p/pip-25.2-py3-none-any.whl":          true,
		"https/files.pythonhosted.org/p/pip-25.2.tar.gz":                    true,
		"https/files.pythonhosted.org/p/pip-25.2.zip":                       true,
		"https/files.pythonhosted.org/p/pip-25.2-py3-none-any.whl.metadata": false,
		"https/files.pythonhosted.org/p/pip-25.2.whl.provenance":            false,
	} {
		if got := a.VerifiesContent(registry.Artifact{Path: path}); got != want {
			t.Errorf("VerifiesContent(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestVersionFromFilename(t *testing.T) {
	for name, want := range map[string]string{
		"pip-25.2-py3-none-any.whl":               "25.2",
		"numpy-2.0.0-1-cp312-cp312-win_amd64.whl": "2.0.0",
		"requests-2.32.3.tar.gz":                  "2.32.3",
		"zope-interface-6.4.zip":                  "6.4",
		"nonsense.tar.gz":                         "",
		"a-b.whl":                                 "",
	} {
		got, ok := versionFromFilename(name)
		if got != want || ok != (want != "") {
			t.Errorf("versionFromFilename(%q) = %q, %v; want %q", name, got, ok, want)
		}
	}
}
