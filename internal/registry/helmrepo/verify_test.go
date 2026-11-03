package helmrepo

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/clearsign"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

var chartBytes = []byte("the chart archive")

func hexSHA256(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func newSigner(t *testing.T) *openpgp.Entity {
	t.Helper()
	e, err := openpgp.NewEntity("Chart Signer", "", "signer@example.test", nil)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// registered is the key store of a mirror with signer's public key in it.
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

// provenance is a provenance file as `helm package --sign` writes it: the
// chart's metadata, three dots, and the digest of the archive, clear-signed.
func provenance(t *testing.T, signer *openpgp.Entity, file, digest string) []byte {
	t.Helper()
	text := fmt.Sprintf("apiVersion: v2\nname: nginx\nversion: 1.2.0\n\n...\nfiles:\n  %s: sha256:%s\n", file, digest)
	var out bytes.Buffer
	w, err := clearsign.Encode(&out, signer.PrivateKey, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte(text))
	_ = w.Close()
	return out.Bytes()
}

// chartRepo serves an index listing nginx 1.2.0, the chart and, when prov is
// not nil, its provenance file.
func chartRepo(t *testing.T, prov []byte) *Adapter {
	t.Helper()
	t.Cleanup(registry.ForgetIndexMemos)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.yaml":
			_, _ = fmt.Fprint(w, "apiVersion: v1\nentries:\n  nginx:\n  - name: nginx\n    version: 1.2.0\n    urls:\n    - charts/nginx-1.2.0.tgz\n")
		case "/charts/nginx-1.2.0.tgz":
			_, _ = w.Write(chartBytes)
		case "/charts/nginx-1.2.0.tgz.prov":
			if prov == nil {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(prov)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return NewForUpstream(srv.URL, srv.Client())
}

func chartFile(t *testing.T, content []byte) registry.ContentFile {
	t.Helper()
	p := filepath.Join(t.TempDir(), "chart.tgz")
	if err := os.WriteFile(p, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return registry.ContentFile{Path: p}
}

var nginxChart = registry.Artifact{Ecosystem: "helm", Name: "nginx", Version: "1.2.0", Path: "nginx-1.2.0.tgz"}

func TestVerifiesContent(t *testing.T) {
	a := &Adapter{}
	for name, tc := range map[string]struct {
		art  registry.Artifact
		want bool
	}{
		"chart":      {nginxChart, true},
		"provenance": {registry.Artifact{Name: "nginx", Version: "1.2.0", Path: "nginx-1.2.0.tgz.prov"}, false},
		"index":      {registry.Artifact{Path: IndexPath}, false},
		"no version": {registry.Artifact{Name: "nginx", Path: "nginx-1.2.0.tgz"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := a.VerifiesContent(tc.art); got != tc.want {
				t.Errorf("VerifiesContent = %v, want %v", got, tc.want)
			}
		})
	}
	if a.VerificationScheme() != registry.SchemeSignature {
		t.Errorf("scheme = %q", a.VerificationScheme())
	}
}

func TestVerifyContent_AChartItsSignedProvenanceVouchesFor(t *testing.T) {
	signer := newSigner(t)
	a := chartRepo(t, provenance(t, signer, "nginx-1.2.0.tgz", hexSHA256(chartBytes)))
	a.Keys = registered(t, signer)
	got := a.VerifyContent(context.Background(), nginxChart, chartFile(t, chartBytes))
	if got.State != registry.VerificationVerified || got.KeyID == "" || got.Scheme != registry.SchemeSignature {
		t.Fatalf("verification = %+v, want verified by a named key", got)
	}
}

func TestVerifyContent_FindsWhatIsWrong(t *testing.T) {
	signer, stranger := newSigner(t), newSigner(t)
	for name, tc := range map[string]struct {
		prov    []byte
		keys    signingkeys.Provider
		chart   []byte
		want    registry.VerificationState
		missing bool
	}{
		"the repository publishes no provenance": {nil, registered(t, signer), chartBytes, registry.VerificationUnsigned, true},
		"the chart is not what is signed": {
			provenance(t, signer, "nginx-1.2.0.tgz", hexSHA256([]byte("another chart"))), registered(t, signer), chartBytes, registry.VerificationInvalid, false,
		},
		"signed by a key that is not registered": {
			provenance(t, stranger, "nginx-1.2.0.tgz", hexSHA256(chartBytes)), registered(t, signer), chartBytes, registry.VerificationUnverifiable, false,
		},
		"a digest for another file": {
			provenance(t, signer, "other-1.0.0.tgz", hexSHA256(chartBytes)), registered(t, signer), chartBytes, registry.VerificationInvalid, false,
		},
		"not a signed document": {
			[]byte("files:\n  nginx-1.2.0.tgz: sha256:" + hexSHA256(chartBytes) + "\n"), registered(t, signer), chartBytes, registry.VerificationInvalid, false,
		},
		"no keys are registered": {
			provenance(t, signer, "nginx-1.2.0.tgz", hexSHA256(chartBytes)), registered(t), chartBytes, registry.VerificationUnverifiable, false,
		},
	} {
		t.Run(name, func(t *testing.T) {
			a := chartRepo(t, tc.prov)
			a.Keys = tc.keys
			got := a.VerifyContent(context.Background(), nginxChart, chartFile(t, tc.chart))
			if got.State != tc.want || got.Reason == "" {
				t.Errorf("verification = %+v, want state %s with a reason", got, tc.want)
			}
		})
	}
}

func TestVerifyContent_AMirrorWithoutKeyStorageHasNothingToCheckAgainst(t *testing.T) {
	a := chartRepo(t, nil)
	if got := a.VerifyContent(context.Background(), nginxChart, chartFile(t, chartBytes)); got.State != registry.VerificationNotApplicable {
		t.Errorf("verification = %+v, want not applicable for an adapter bound to no registry", got)
	}
}

func TestVerifyContent_AChartNoLongerListedCannotBeChecked(t *testing.T) {
	signer := newSigner(t)
	a := chartRepo(t, provenance(t, signer, "gone-1.0.0.tgz", hexSHA256(chartBytes)))
	a.Keys = registered(t, signer)
	art := registry.Artifact{Ecosystem: "helm", Name: "gone", Version: "1.0.0", Path: "gone-1.0.0.tgz"}
	if got := a.VerifyContent(context.Background(), art, chartFile(t, chartBytes)); got.State != registry.VerificationUnverifiable {
		t.Errorf("verification = %+v, want unverifiable", got)
	}
}

// The provenance file is fetched from the chart's own host only, and a host the
// mirror does not list is not contacted.
func TestVerifyContent_AProvenanceOnAnUnlistedHostIsNotFetched(t *testing.T) {
	signer := newSigner(t)
	var hits int
	t.Cleanup(registry.ForgetIndexMemos)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	t.Cleanup(other.Close)
	repo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, "apiVersion: v1\nentries:\n  nginx:\n  - name: nginx\n    version: 1.2.0\n    urls:\n    - %s/nginx-1.2.0.tgz\n", other.URL)
	}))
	t.Cleanup(repo.Close)
	a := NewForUpstream(repo.URL, repo.Client())
	a.Keys = registered(t, signer)
	got := a.VerifyContent(context.Background(), nginxChart, chartFile(t, chartBytes))
	if got.State != registry.VerificationUnverifiable || hits != 0 {
		t.Errorf("verification = %+v after %d requests to the unlisted host, want unverifiable and none", got, hits)
	}
}

func TestProvenanceDigests(t *testing.T) {
	good := hexSHA256([]byte("x"))
	for name, tc := range map[string]struct {
		text string
		want map[string]string
		fail bool
	}{
		"one file":         {"name: a\n\n...\nfiles:\n  a-1.tgz: sha256:" + good + "\n", map[string]string{"a-1.tgz": good}, false},
		"upper case":       {"name: a\n\n...\nfiles:\n  a-1.tgz: sha256:" + hexUpper(good) + "\n", map[string]string{"a-1.tgz": good}, false},
		"no separator":     {"files:\n  a-1.tgz: sha256:" + good + "\n", nil, true},
		"not a sha256":     {"name: a\n\n...\nfiles:\n  a-1.tgz: md5:abc\n", nil, true},
		"no files section": {"name: a\n\n...\nother: 1\n", nil, true},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := provenanceDigests([]byte(tc.text))
			if (err != nil) != tc.fail {
				t.Fatalf("err = %v, want failure: %v", err, tc.fail)
			}
			for k, v := range tc.want {
				if got[k] != v {
					t.Errorf("%s = %q, want %q", k, got[k], v)
				}
			}
		})
	}
}

func hexUpper(s string) string { return string(bytes.ToUpper([]byte(s))) }
