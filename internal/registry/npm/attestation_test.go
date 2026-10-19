package npm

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

const sigstoreTgz = "sigstore-3.0.0.tgz"

// registryNpmjs serves the attestations API and counts requests.
type registryNpmjs struct {
	srv    *httptest.Server
	status int
	body   []byte
	hits   atomic.Int32
	path   atomic.Value
}

func newRegistryNpmjs(t *testing.T) *registryNpmjs {
	t.Helper()
	body, err := os.ReadFile("testdata/sigstore-3.0.0.attestations.json")
	if err != nil {
		t.Fatal(err)
	}
	r := &registryNpmjs{status: http.StatusOK, body: body}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.hits.Add(1)
		r.path.Store(req.URL.EscapedPath())
		if r.status != http.StatusOK {
			w.WriteHeader(r.status)
			return
		}
		_, _ = w.Write(r.body)
	}))
	t.Cleanup(r.srv.Close)
	return r
}

// adapter is a public-registry adapter whose requests land on r.
func (r *registryNpmjs) adapter() *Adapter {
	target, _ := url.Parse(r.srv.URL)
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		req = req.Clone(req.Context())
		req.URL.Scheme, req.URL.Host = target.Scheme, target.Host
		return http.DefaultTransport.RoundTrip(req)
	})}
	return NewForUpstream("https://registry.npmjs.org", client)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func sigstoreArt() registry.Artifact {
	return registry.Artifact{Ecosystem: "npm", Name: "sigstore", Path: "sigstore/-/" + sigstoreTgz}
}

func sigstoreFile() registry.ContentFile {
	return registry.ContentFile{Path: "testdata/" + sigstoreTgz}
}

// sigstore's own release, with the build provenance npm serves for it.
func TestVerifyAttestation_RealSigstoreProvenance(t *testing.T) {
	r := newRegistryNpmjs(t)
	v := r.adapter().VerifyAttestation(context.Background(), sigstoreArt(), sigstoreFile())
	if v.State != registry.VerificationVerified || v.Scheme != registry.SchemeAttestation {
		t.Fatalf("verify = %+v", v)
	}
	if !strings.Contains(v.KeyID, "sigstore/sigstore-js") {
		t.Fatalf("publisher = %q, want sigstore-js's workflow", v.KeyID)
	}
	if got := r.path.Load(); got != "/-/npm/v1/attestations/sigstore@3.0.0" {
		t.Fatalf("asked %v", got)
	}
}

func TestVerifyAttestation_ScopedPackageName(t *testing.T) {
	r := newRegistryNpmjs(t)
	art := registry.Artifact{Ecosystem: "npm", Name: "@sigstore/bundle", Path: "@sigstore/bundle/-/bundle-3.0.0.tgz"}
	// The provenance served (sigstore's own) names pkg:npm/sigstore@3.0.0, not
	// @sigstore/bundle, so a provenance for a different package must not verify
	// for this one even though its bytes hash the same.
	v := r.adapter().VerifyAttestation(context.Background(), art, sigstoreFile())
	if v.State == registry.VerificationVerified {
		t.Fatalf("provenance for another package was accepted for @sigstore/bundle: %+v", v)
	}
	if got := r.path.Load(); got != "/-/npm/v1/attestations/@sigstore%2Fbundle@3.0.0" {
		t.Fatalf("asked %v", got)
	}
}

// Regression guard for the 2026-10-19c security audit Finding 14: a
// provenance for sigstore@3.0.0 must not vouch for sigstore@9.9.9, whose bytes
// the request claims are this version. The subject names the version.
func TestVerifyAttestation_WrongVersionIsNotVerified(t *testing.T) {
	r := newRegistryNpmjs(t)
	art := registry.Artifact{Ecosystem: "npm", Name: "sigstore", Path: "sigstore/-/sigstore-9.9.9.tgz"}
	if v := r.adapter().VerifyAttestation(context.Background(), art, sigstoreFile()); v.State == registry.VerificationVerified {
		t.Fatalf("provenance for 3.0.0 was accepted for 9.9.9: %+v", v)
	}
}

func TestVerifyAttestation_ModifiedTarballIsInvalid(t *testing.T) {
	b, err := os.ReadFile("testdata/" + sigstoreTgz)
	if err != nil {
		t.Fatal(err)
	}
	b[len(b)/2] ^= 0xFF
	p := filepath.Join(t.TempDir(), sigstoreTgz)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	v := newRegistryNpmjs(t).adapter().VerifyAttestation(context.Background(), sigstoreArt(), registry.ContentFile{Path: p})
	if v.State != registry.VerificationInvalid || v.Reason == "" {
		t.Fatalf("verify = %+v, want invalid", v)
	}
}

// Only the publish attestation, signed by the registry's own key, is present:
// there is no build provenance to check.
func TestVerifyAttestation_NoProvenancePublished(t *testing.T) {
	r := newRegistryNpmjs(t)
	r.body = []byte(`{"attestations":[{"predicateType":"https://github.com/npm/attestation/tree/main/specs/publish/v0.1","bundle":{}}]}`)
	if v := r.adapter().VerifyAttestation(context.Background(), sigstoreArt(), sigstoreFile()); v.State != registry.VerificationUnsigned {
		t.Fatalf("publish-only = %+v, want unsigned", v)
	}
	r.status = http.StatusNotFound
	if v := r.adapter().VerifyAttestation(context.Background(), sigstoreArt(), sigstoreFile()); v.State != registry.VerificationUnsigned {
		t.Fatalf("404 = %+v, want unsigned", v)
	}
}

func TestVerifyAttestation_RegistryErrorIsNotAVerdict(t *testing.T) {
	for _, code := range []int{http.StatusInternalServerError, http.StatusTooManyRequests, http.StatusForbidden} {
		r := newRegistryNpmjs(t)
		r.status = code
		if v := r.adapter().VerifyAttestation(context.Background(), sigstoreArt(), sigstoreFile()); v.State != registry.VerificationUnverifiable {
			t.Fatalf("status %d: verify = %+v", code, v)
		}
	}
}

// A private registry's package names are never sent to npmjs.
func TestVerifyAttestation_OnlyThePublicRegistryIsAsked(t *testing.T) {
	r := newRegistryNpmjs(t)
	private := NewForUpstream(r.srv.URL, r.srv.Client())
	if private.HasAttestations(sigstoreArt()) {
		t.Fatal("a private registry has attestations")
	}
	if v := private.VerifyAttestation(context.Background(), sigstoreArt(), sigstoreFile()); v.State != registry.VerificationNotApplicable || r.hits.Load() != 0 {
		t.Fatalf("verify = %+v, requests = %d", v, r.hits.Load())
	}
}

func TestHasAttestations(t *testing.T) {
	a := NewForUpstream("https://registry.npmjs.org/", nil)
	for path, want := range map[string]bool{
		"sigstore/-/" + sigstoreTgz: true,
		"sigstore":                  false,
		"sigstore/3.0.0":            false,
	} {
		if got := a.HasAttestations(registry.Artifact{Name: "sigstore", Path: path}); got != want {
			t.Errorf("HasAttestations(%q) = %v, want %v", path, got, want)
		}
	}
}
