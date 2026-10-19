package oci

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/clearsign"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

const (
	chartRepo = "charts/nginx"
	chartName = "nginx"
	chartVer  = "1.2.0"
)

var chartArchive = []byte("the chart archive")

func digestOf(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func newSigner(t *testing.T) *openpgp.Entity {
	t.Helper()
	e, err := openpgp.NewEntity("Chart Signer", "", "signer@example.test", nil)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// registered is the key store of a mirror with the signers' public keys in it.
func registered(t *testing.T, signers ...*openpgp.Entity) signingkeys.Provider {
	t.Helper()
	var keys []signingkeys.Key
	for _, s := range signers {
		var pub bytes.Buffer
		w, err := armor.Encode(&pub, openpgp.PublicKeyType, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Serialize(w); err != nil {
			t.Fatal(err)
		}
		_ = w.Close()
		parsed, err := signingkeys.Parse(pub.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, signingkeys.Key{KeyType: signingkeys.KeyTypeOpenPGP, PublicKey: parsed[0].PublicKey, Fingerprint: parsed[0].Fingerprint, KeyID: parsed[0].KeyID})
	}
	return func(context.Context) ([]signingkeys.Key, error) { return keys, nil }
}

// provenanceFile is a provenance file as `helm package --sign` writes it: the
// chart's metadata, three dots, and the digest of the archive, clear-signed.
func provenanceFile(t *testing.T, signer *openpgp.Entity, file, digest string) []byte {
	return provenanceFileFor(t, signer, chartName, chartVer, file, digest)
}

func provenanceFileFor(t *testing.T, signer *openpgp.Entity, name, ver, file, digest string) []byte {
	t.Helper()
	text := fmt.Sprintf("apiVersion: v2\nname: %s\nversion: %s\n\n...\nfiles:\n  %s: %s\n", name, ver, file, digest)
	var out bytes.Buffer
	w, err := clearsign.Encode(&out, signer.PrivateKey, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte(text))
	_ = w.Close()
	return out.Bytes()
}

// chartRegistry serves the config blob and provenance blob of one chart, and
// records what it was asked.
type chartRegistry struct {
	srv *httptest.Server

	mu     sync.Mutex
	blobs  map[string][]byte // by digest
	status int
	auth   []string
}

func newChartRegistry(t *testing.T) *chartRegistry {
	t.Helper()
	r := &chartRegistry{blobs: map[string][]byte{}}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.auth = append(r.auth, req.Header.Get("Authorization"))
		if r.status != 0 {
			w.WriteHeader(r.status)
			return
		}
		prefix := "/v2/" + chartRepo + "/blobs/"
		if len(req.URL.Path) > len(prefix) && req.URL.Path[:len(prefix)] == prefix {
			if b, ok := r.blobs[req.URL.Path[len(prefix):]]; ok {
				_, _ = w.Write(b)
				return
			}
		}
		http.NotFound(w, req)
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *chartRegistry) add(b []byte) string {
	d := digestOf(b)
	r.mu.Lock()
	r.blobs[d] = b
	r.mu.Unlock()
	return d
}

func (r *chartRegistry) adapter(keys signingkeys.Provider) *Adapter {
	u, _ := url.Parse(r.srv.URL)
	a := New("helm", u.Host)
	a.Scheme = "http"
	a.Client = r.srv.Client()
	a.Keys = keys
	return a
}

// chart is a pushed chart: its manifest file, ready to be judged.
type chart struct {
	manifest registry.ContentFile
	art      registry.Artifact
}

// pushChart serves a chart whose config names nginx 1.2.0 and whose chart layer
// is archive, with a provenance layer holding prov when it is not nil, and
// returns the manifest to judge.
func pushChart(t *testing.T, r *chartRegistry, archive, prov []byte) chart {
	t.Helper()
	config, _ := json.Marshal(map[string]string{"name": chartName, "version": chartVer})
	layers := []map[string]any{{"mediaType": helmChartType, "digest": digestOf(archive), "size": len(archive)}}
	if prov != nil {
		layers = append(layers, map[string]any{"mediaType": helmProvType, "digest": r.add(prov), "size": len(prov)})
	}
	manifest, _ := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"config":        map[string]any{"mediaType": helmConfigType, "digest": r.add(config), "size": len(config)},
		"layers":        layers,
	})
	p := filepath.Join(t.TempDir(), "manifest.json")
	if err := os.WriteFile(p, manifest, 0o600); err != nil {
		t.Fatal(err)
	}
	return chart{
		manifest: registry.ContentFile{Path: p},
		art:      registry.Artifact{Ecosystem: "helm", Name: chartRepo, Path: "manifests/" + digestOf(manifest)},
	}
}

func chartFileName() string { return chartName + "-" + chartVer + ".tgz" }

func TestVerifyContent_AChartItsSignedProvenanceVouchesFor(t *testing.T) {
	signer := newSigner(t)
	r := newChartRegistry(t)
	c := pushChart(t, r, chartArchive, provenanceFile(t, signer, chartFileName(), digestOf(chartArchive)))

	v := r.adapter(registered(t, signer)).VerifyContent(context.Background(), c.art, c.manifest)
	if v.State != registry.VerificationVerified || v.Scheme != registry.SchemeSignature || v.KeyID == "" {
		t.Fatalf("verify = %+v", v)
	}
}

// pushNamedChart is pushChart with a config that names name/ver (so the served
// repository/tag can be made to disagree with the chart the provenance signs).
func pushNamedChart(t *testing.T, r *chartRegistry, name, ver string, archive, prov []byte) chart {
	t.Helper()
	config, _ := json.Marshal(map[string]string{"name": name, "version": ver})
	layers := []map[string]any{
		{"mediaType": helmChartType, "digest": r.add(archive), "size": len(archive)},
		{"mediaType": helmProvType, "digest": r.add(prov), "size": len(prov)},
	}
	manifest, _ := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"config":        map[string]any{"mediaType": helmConfigType, "digest": r.add(config), "size": len(config)},
		"layers":        layers,
	})
	p := filepath.Join(t.TempDir(), "manifest.json")
	if err := os.WriteFile(p, manifest, 0o600); err != nil {
		t.Fatal(err)
	}
	return chart{
		manifest: registry.ContentFile{Path: p},
		art:      registry.Artifact{Ecosystem: "helm", Name: chartRepo, Path: "manifests/" + digestOf(manifest)},
	}
}

// Regression guard for the 2026-10-19c security audit Finding 13: a chart's
// provenance is bound to the repository served, not to the upstream-chosen
// config blob. A genuinely signed redis chart served as charts/nginx (whose
// base is nginx) does not verify.
func TestVerifyContent_ProvenanceMustNameTheServedChart(t *testing.T) {
	signer := newSigner(t)
	r := newChartRegistry(t)
	archive := []byte("redis chart archive")
	prov := provenanceFile(t, signer, "redis-1.0.0.tgz", digestOf(archive))
	c := pushNamedChart(t, r, "redis", "1.0.0", archive, prov)

	if v := r.adapter(registered(t, signer)).VerifyContent(context.Background(), c.art, c.manifest); v.State == registry.VerificationVerified {
		t.Fatalf("a redis chart's provenance verified when served as charts/nginx: %+v", v)
	}
}

// Regression guard for the 2026-10-19c security audit Finding 13: a tag pull
// binds the version too. The provenance for 1.2.0 vouches for a pull by that
// tag but not by another; a digest pull (no tag) binds only the name. Helm
// encodes "+" as "_" in a tag.
func TestVerifyContent_ProvenanceMustNameTheTagServed(t *testing.T) {
	signer := newSigner(t)
	r := newChartRegistry(t)
	c := pushChart(t, r, chartArchive, provenanceFile(t, signer, chartFileName(), digestOf(chartArchive)))
	adapter := r.adapter(registered(t, signer))

	c.art.Version = chartVer // tag == version
	if v := adapter.VerifyContent(context.Background(), c.art, c.manifest); v.State != registry.VerificationVerified {
		t.Fatalf("a chart pulled by its own version tag was not verified: %+v", v)
	}
	c.art.Version = "9.9.9" // a different tag
	if v := adapter.VerifyContent(context.Background(), c.art, c.manifest); v.State == registry.VerificationVerified {
		t.Fatalf("a 1.2.0 chart verified when pulled as tag 9.9.9: %+v", v)
	}

	// Build metadata: version 1.2.0+build is tagged 1.2.0_build.
	ar := []byte("build-metadata chart archive")
	bc := pushNamedChart(t, r, chartName, "1.2.0+build", ar, provenanceFileFor(t, signer, chartName, "1.2.0+build", chartName+"-1.2.0+build.tgz", digestOf(ar)))
	bc.art.Version = "1.2.0_build"
	if v := adapter.VerifyContent(context.Background(), bc.art, bc.manifest); v.State != registry.VerificationVerified {
		t.Fatalf("a chart whose version has build metadata was not verified under its encoded tag: %+v", v)
	}
}

func TestVerifyContent_FindsWhatIsWrongWithAChartsProvenance(t *testing.T) {
	signer := newSigner(t)
	other := newSigner(t)
	for _, tc := range []struct {
		name  string
		prov  func() []byte
		keys  signingkeys.Provider
		state registry.VerificationState
	}{
		{"states the digest of another archive", func() []byte {
			return provenanceFile(t, signer, chartFileName(), digestOf([]byte("another archive")))
		}, registered(t, signer), registry.VerificationInvalid},
		{"names another chart file", func() []byte {
			return provenanceFile(t, signer, "other-1.0.0.tgz", digestOf(chartArchive))
		}, registered(t, signer), registry.VerificationInvalid},
		{"is signed by a key the mirror does not hold", func() []byte {
			return provenanceFile(t, other, chartFileName(), digestOf(chartArchive))
		}, registered(t, signer), registry.VerificationUnverifiable},
		{"is not a signed document", func() []byte { return []byte("not a provenance file") }, registered(t, signer), registry.VerificationInvalid},
		{"has no key to check it against", func() []byte {
			return provenanceFile(t, signer, chartFileName(), digestOf(chartArchive))
		}, registered(t), registry.VerificationUnverifiable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newChartRegistry(t)
			c := pushChart(t, r, chartArchive, tc.prov())
			v := r.adapter(tc.keys).VerifyContent(context.Background(), c.art, c.manifest)
			if v.State != tc.state || v.Reason == "" {
				t.Fatalf("verify = %+v, want %s with a reason", v, tc.state)
			}
		})
	}
}

// A chart pushed without --sign has no provenance layer: unsigned, which a
// policy refuses only when it requires a signature.
func TestVerifyContent_AChartWithNoProvenanceIsUnsigned(t *testing.T) {
	signer := newSigner(t)
	r := newChartRegistry(t)
	c := pushChart(t, r, chartArchive, nil)
	v := r.adapter(registered(t, signer)).VerifyContent(context.Background(), c.art, c.manifest)
	if v.State != registry.VerificationUnsigned {
		t.Fatalf("verify = %+v", v)
	}
}

// What the registry serves as the provenance layer is held to the digest the
// manifest gives it.
func TestVerifyContent_AProvenanceBlobThatIsNotItsDigestIsInvalid(t *testing.T) {
	signer := newSigner(t)
	r := newChartRegistry(t)
	prov := provenanceFile(t, signer, chartFileName(), digestOf(chartArchive))
	c := pushChart(t, r, chartArchive, prov)
	r.mu.Lock()
	r.blobs[digestOf(prov)] = append(append([]byte{}, prov...), "tampered"...)
	r.mu.Unlock()
	v := r.adapter(registered(t, signer)).VerifyContent(context.Background(), c.art, c.manifest)
	if v.State != registry.VerificationInvalid {
		t.Fatalf("verify = %+v", v)
	}
}

// A registry that is down or refuses the request has not said the chart is
// unsigned, so nothing is concluded.
func TestVerifyContent_UpstreamErrorIsNotAVerdictOnAChart(t *testing.T) {
	signer := newSigner(t)
	for _, code := range []int{http.StatusInternalServerError, http.StatusForbidden, http.StatusTooManyRequests} {
		r := newChartRegistry(t)
		c := pushChart(t, r, chartArchive, provenanceFile(t, signer, chartFileName(), digestOf(chartArchive)))
		r.status = code
		v := r.adapter(registered(t, signer)).VerifyContent(context.Background(), c.art, c.manifest)
		if v.State != registry.VerificationUnverifiable {
			t.Fatalf("status %d: verify = %+v", code, v)
		}
	}
}

func TestVerifyContent_NothingToCheckAChartAgainst(t *testing.T) {
	signer := newSigner(t)
	r := newChartRegistry(t)
	c := pushChart(t, r, chartArchive, provenanceFile(t, signer, chartFileName(), digestOf(chartArchive)))
	if v := r.adapter(nil).VerifyContent(context.Background(), c.art, c.manifest); v.State != registry.VerificationNotApplicable {
		t.Fatalf("unbound = %+v", v)
	}
	if len(r.auth) != 0 {
		t.Fatalf("with nothing to check against the registry was contacted %d times", len(r.auth))
	}
}

func TestVerifyContent_FetchesTheProvenanceWithTheMirrorsCredential(t *testing.T) {
	signer := newSigner(t)
	r := newChartRegistry(t)
	c := pushChart(t, r, chartArchive, provenanceFile(t, signer, chartFileName(), digestOf(chartArchive)))
	c.manifest.Credential = func(context.Context) (*registry.Credential, error) {
		return &registry.Credential{Scheme: "bearer", Token: "s3cret"}, nil
	}
	if v := r.adapter(registered(t, signer)).VerifyContent(context.Background(), c.art, c.manifest); v.State != registry.VerificationVerified {
		t.Fatalf("verify = %+v", v)
	}
	for _, a := range r.auth {
		if a != "Bearer s3cret" {
			t.Fatalf("the registry saw Authorization %q", r.auth)
		}
	}
}

// A manifest that is not a chart, or is a signature image, has nothing to judge.
// A non-chart manifest pulled by digest through a Helm mirror is unsigned
// content a Helm consumer cannot verify, not "not applicable" — the latter
// passes signatures: require. Regression guard for the 2026-10-19 security audit
// Finding 3 residual.
func TestVerifyContent_ANonChartManifestOnAHelmMirrorIsUnsigned(t *testing.T) {
	signer := newSigner(t)
	r := newChartRegistry(t)
	p := filepath.Join(t.TempDir(), "image.json")
	image := `{"schemaVersion":2,"config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":"sha256:` + string(bytes.Repeat([]byte("a"), 64)) + `"},"layers":[]}`
	if err := os.WriteFile(p, []byte(image), 0o600); err != nil {
		t.Fatal(err)
	}
	art := registry.Artifact{Ecosystem: "helm", Name: chartRepo, Path: "manifests/" + digestOf([]byte(image))}
	if v := r.adapter(registered(t, signer)).VerifyContent(context.Background(), art, registry.ContentFile{Path: p}); v.State != registry.VerificationUnsigned {
		t.Fatalf("verify = %+v, want unsigned", v)
	}
}

// A real signature/attestation manifest (every layer a signature payload)
// carries nothing to verify, so it stays NotApplicable even on a Helm mirror —
// the non-chart→Unsigned rule above must not over-refuse it.
func TestVerifyContent_ASignatureManifestOnAHelmMirrorStaysNotApplicable(t *testing.T) {
	signer := newSigner(t)
	r := newChartRegistry(t)
	p := filepath.Join(t.TempDir(), "sig.json")
	sig := `{"schemaVersion":2,"config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":"sha256:` + string(bytes.Repeat([]byte("a"), 64)) + `"},` +
		`"layers":[{"mediaType":"application/vnd.dev.cosign.simplesigning.v1+json","digest":"sha256:` + string(bytes.Repeat([]byte("b"), 64)) + `"}]}`
	if err := os.WriteFile(p, []byte(sig), 0o600); err != nil {
		t.Fatal(err)
	}
	art := registry.Artifact{Ecosystem: "helm", Name: chartRepo, Path: "manifests/" + digestOf([]byte(sig))}
	if v := r.adapter(registered(t, signer)).VerifyContent(context.Background(), art, registry.ContentFile{Path: p}); v.State != registry.VerificationNotApplicable {
		t.Fatalf("verify = %+v, want not applicable", v)
	}
}

// kurra serves the manifest and each blob by digest and the client picks which
// to install, so a manifest carrying two chart-content descriptors is
// ambiguous: kurra would bind provenance to one while a client installs the
// other. It is refused, not judged on the last-wins pick. Regression guard for
// the duplicate-descriptor class.
func TestVerifyContent_AmbiguousChartDescriptorsAreRefused(t *testing.T) {
	signer := newSigner(t)
	r := newChartRegistry(t)
	config, _ := json.Marshal(map[string]string{"name": chartName, "version": chartVer})
	evil := []byte("evil chart archive")
	// A genuinely-attachable modern chart layer AND a second (legacy-typed)
	// chart blob with a different digest: last-wins would bind the prov to one
	// while the client could install the other.
	manifest, _ := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"config":        map[string]any{"mediaType": helmConfigType, "digest": r.add(config), "size": len(config)},
		"layers": []map[string]any{
			{"mediaType": helmChartType, "digest": digestOf(chartArchive), "size": len(chartArchive)},
			{"mediaType": helmChartType, "digest": r.add(evil), "size": len(evil)},
		},
	})
	p := filepath.Join(t.TempDir(), "manifest.json")
	if err := os.WriteFile(p, manifest, 0o600); err != nil {
		t.Fatal(err)
	}
	art := registry.Artifact{Ecosystem: "helm", Name: chartRepo, Path: "manifests/" + digestOf(manifest)}
	if v := r.adapter(registered(t, signer)).VerifyContent(context.Background(), art, registry.ContentFile{Path: p}); v.State != registry.VerificationInvalid {
		t.Fatalf("verify = %+v, want invalid (ambiguous descriptors)", v)
	}
}

// An image and a chart each have two records: a registry signature (a
// signature made with a key registered on the mirror) and a build attestation
// (a keyless cosign signature).
func TestAManifestHasARegistrySignatureAndABuildAttestation(t *testing.T) {
	digestPath := "manifests/" + digestOf([]byte("m"))
	for _, eco := range []string{"helm", "docker"} {
		a := New(eco, "ghcr.io")
		if a.VerificationScheme() != registry.SchemeSignature {
			t.Errorf("%s: the primary record is a %q", eco, a.VerificationScheme())
		}
		if !a.HasAttestations(registry.Artifact{Ecosystem: eco, Name: "x/y", Path: digestPath}) {
			t.Errorf("%s: the keyless signature is not offered as the build attestation", eco)
		}
		if a.HasAttestations(registry.Artifact{Ecosystem: eco, Name: "x/y", Path: "manifests/latest"}) {
			t.Errorf("%s: a manifest fetched by tag is offered an attestation", eco)
		}
	}
}
