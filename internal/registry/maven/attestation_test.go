package maven

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

// sigstore-java 2.3.0's pom and the Sigstore bundle its publisher deployed
// beside it on Maven Central, unmodified.
const (
	sigstorePomPath = "dev/sigstore/sigstore-java/2.3.0/sigstore-java-2.3.0.pom"
	sigstorePomFile = "testdata/sigstore-java-2.3.0.pom"
)

func sigstoreArt() registry.Artifact {
	return registry.Artifact{Ecosystem: "maven", Name: "dev.sigstore:sigstore-java", Version: "2.3.0", Path: sigstorePomPath}
}

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestVerifyAttestation_RealCentralBundle(t *testing.T) {
	u := newUpstream(t)
	u.sigs[sigstorePomPath+".sigstore.json"] = readTestdata(t, "sigstore-java-2.3.0.pom.sigstore.json")

	v := u.adapter().VerifyAttestation(context.Background(), sigstoreArt(), registry.ContentFile{Path: sigstorePomFile})
	if v.State != registry.VerificationVerified || v.Scheme != registry.SchemeAttestation {
		t.Fatalf("verify = %+v", v)
	}
	if v.KeyID == "" || v.Provenance == nil {
		t.Fatalf("a verified bundle says who signed it: %+v", v)
	}
}

// A bundle signs the bytes it was made for, so the same bundle beside a file
// that differs does not verify.
func TestVerifyAttestation_ModifiedFileIsInvalid(t *testing.T) {
	u := newUpstream(t)
	u.sigs[sigstorePomPath+".sigstore.json"] = readTestdata(t, "sigstore-java-2.3.0.pom.sigstore.json")

	tampered := append(readTestdata(t, "sigstore-java-2.3.0.pom"), '\n')
	p := filepath.Join(t.TempDir(), "sigstore-java-2.3.0.pom")
	if err := os.WriteFile(p, tampered, 0o600); err != nil {
		t.Fatal(err)
	}
	v := u.adapter().VerifyAttestation(context.Background(), sigstoreArt(), registry.ContentFile{Path: p})
	if v.State != registry.VerificationInvalid {
		t.Fatalf("verify = %+v", v)
	}
}

// Most files on Central have no bundle: that is unsigned, which the policy
// treats as a failure only for a package it requires one of.
func TestVerifyAttestation_NoBundlePublished(t *testing.T) {
	u := newUpstream(t)
	v := u.adapter().VerifyAttestation(context.Background(), sigstoreArt(), registry.ContentFile{Path: sigstorePomFile})
	if v.State != registry.VerificationUnsigned {
		t.Fatalf("verify = %+v", v)
	}
}

func TestVerifyAttestation_NotABundleIsNotAVerdictOnTheFile(t *testing.T) {
	u := newUpstream(t)
	u.sigs[sigstorePomPath+".sigstore.json"] = []byte("<html>not a bundle</html>")
	v := u.adapter().VerifyAttestation(context.Background(), sigstoreArt(), registry.ContentFile{Path: sigstorePomFile})
	if v.State != registry.VerificationInvalid && v.State != registry.VerificationUnverifiable {
		t.Fatalf("verify = %+v", v)
	}
}

// An upstream that is down or refuses the request has not said the file has no
// bundle, so nothing is concluded.
func TestVerifyAttestation_UpstreamErrorIsNotAVerdict(t *testing.T) {
	for _, code := range []int{http.StatusInternalServerError, http.StatusForbidden, http.StatusTooManyRequests} {
		u := newUpstream(t)
		u.code = code
		v := u.adapter().VerifyAttestation(context.Background(), sigstoreArt(), registry.ContentFile{Path: sigstorePomFile})
		if v.State != registry.VerificationUnverifiable {
			t.Fatalf("status %d: verify = %+v", code, v)
		}
	}
}

func TestVerifyAttestation_FetchesTheBundleWithTheMirrorsCredential(t *testing.T) {
	u := newUpstream(t)
	u.sigs[sigstorePomPath+".sigstore.json"] = readTestdata(t, "sigstore-java-2.3.0.pom.sigstore.json")
	file := registry.ContentFile{Path: sigstorePomFile}
	file.Credential = func(context.Context) (*registry.Credential, error) {
		return &registry.Credential{Scheme: "bearer", Token: "s3cret"}, nil
	}
	v := u.adapter().VerifyAttestation(context.Background(), sigstoreArt(), file)
	if v.State != registry.VerificationVerified {
		t.Fatalf("verify = %+v", v)
	}
	if len(u.auth) != 1 || u.auth[0] != "Bearer s3cret" {
		t.Fatalf("upstream saw Authorization %q", u.auth)
	}

	// A credential that is configured but unusable means the upstream is not
	// contacted at all.
	u.auth = nil
	file.Credential = func(context.Context) (*registry.Credential, error) { return nil, errors.New("deleted") }
	if v := u.adapter().VerifyAttestation(context.Background(), sigstoreArt(), file); v.State != registry.VerificationUnverifiable || len(u.auth) != 0 {
		t.Fatalf("verify = %+v, upstream requests = %d", v, len(u.auth))
	}
}

// The check needs no signing keys: a mirror with none registered still judges a
// bundle.
func TestVerifyAttestation_NeedsNoSigningKeys(t *testing.T) {
	u := newUpstream(t)
	u.sigs[sigstorePomPath+".sigstore.json"] = readTestdata(t, "sigstore-java-2.3.0.pom.sigstore.json")
	unbound := NewForUpstream(u.srv.URL, u.srv.Client())
	v := unbound.VerifyAttestation(context.Background(), sigstoreArt(), registry.ContentFile{Path: sigstorePomFile})
	if v.State != registry.VerificationVerified {
		t.Fatalf("verify = %+v", v)
	}
}

// A bundle can sign any file a signature can, and is not itself one.
func TestHasAttestations(t *testing.T) {
	a := &Adapter{}
	for path, want := range map[string]bool{
		jarPath:                              true,
		"org/example/lib/1.0/lib-1.0.pom":    true,
		"org/example/lib/1.0/lib-1.0.module": true,
		jarPath + ".sigstore.json":           false,
		jarPath + ".sigstore.json.sha1":      false,
		jarPath + ".asc":                     false,
		jarPath + ".sha1":                    false,
		"org/example/lib/maven-metadata.xml": false,
		"":                                   false,
	} {
		if got := a.HasAttestations(registry.Artifact{Path: path}); got != want {
			t.Errorf("HasAttestations(%q) = %v, want %v", path, got, want)
		}
	}
}
