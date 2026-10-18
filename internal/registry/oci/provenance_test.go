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
	t.Helper()
	text := fmt.Sprintf("apiVersion: v2\nname: %s\nversion: %s\n\n...\nfiles:\n  %s: %s\n", chartName, chartVer, file, digest)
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
func TestVerifyContent_ANonChartManifestIsNotApplicable(t *testing.T) {
	signer := newSigner(t)
	r := newChartRegistry(t)
	p := filepath.Join(t.TempDir(), "image.json")
	image := `{"schemaVersion":2,"config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":"sha256:` + string(bytes.Repeat([]byte("a"), 64)) + `"},"layers":[]}`
	if err := os.WriteFile(p, []byte(image), 0o600); err != nil {
		t.Fatal(err)
	}
	art := registry.Artifact{Ecosystem: "helm", Name: chartRepo, Path: "manifests/" + digestOf([]byte(image))}
	if v := r.adapter(registered(t, signer)).VerifyContent(context.Background(), art, registry.ContentFile{Path: p}); v.State != registry.VerificationNotApplicable {
		t.Fatalf("verify = %+v", v)
	}
}

// A chart has two records: the provenance file is its registry signature, and
// a cosign signature is its build attestation. An image has one, its cosign
// signature.
func TestAChartHasTwoVerificationsAndAnImageOne(t *testing.T) {
	helm, docker := New("helm", "ghcr.io"), New("docker", "ghcr.io")
	digestPath := "manifests/" + digestOf([]byte("m"))
	art := func(a *Adapter) registry.Artifact {
		return registry.Artifact{Ecosystem: a.Name(), Name: "x/y", Path: digestPath}
	}

	if helm.VerificationScheme() != registry.SchemeSignature || docker.VerificationScheme() != registry.SchemeAttestation {
		t.Fatalf("schemes: helm %q, docker %q", helm.VerificationScheme(), docker.VerificationScheme())
	}
	if !helm.HasAttestations(art(helm)) {
		t.Error("a chart's cosign signature is not offered as its attestation")
	}
	if docker.HasAttestations(art(docker)) {
		t.Error("an image's cosign signature is offered as a second record beside itself")
	}
	if helm.HasAttestations(registry.Artifact{Name: "x/y", Path: "manifests/latest"}) {
		t.Error("a manifest fetched by tag is offered an attestation")
	}
}
