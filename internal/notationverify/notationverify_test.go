package notationverify

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"math/big"
	"testing"
	"time"

	"github.com/notaryproject/notation-core-go/signature"
)

var epoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// pki is a root, an intermediate and a signing certificate, with the keys.
type pki struct {
	root, inter, leaf          *x509.Certificate
	rootKey, interKey, leafKey *ecdsa.PrivateKey
}

func newKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func issue(t *testing.T, tmpl, parent *x509.Certificate, pub *ecdsa.PublicKey, signer *ecdsa.PrivateKey) *x509.Certificate {
	t.Helper()
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, pub, signer)
	if err != nil {
		t.Fatal(err)
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

var serial int64 = 100

func ca(name string, pathLen int) *x509.Certificate {
	serial++
	return &x509.Certificate{
		SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: name, Organization: []string{"conformance"}},
		NotBefore: epoch, NotAfter: epoch.AddDate(10, 0, 0),
		IsCA: true, BasicConstraintsValid: true, MaxPathLen: pathLen, MaxPathLenZero: pathLen == 0,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
}

// newPKI makes a chain whose signing certificate is valid from notBefore to
// notAfter.
func newPKI(t *testing.T, notBefore, notAfter time.Time) pki {
	t.Helper()
	p := pki{rootKey: newKey(t), interKey: newKey(t), leafKey: newKey(t)}
	rootT := ca("root "+t.Name(), 2)
	p.root = issue(t, rootT, rootT, &p.rootKey.PublicKey, p.rootKey)
	interT := ca("intermediate "+t.Name(), 1)
	p.inter = issue(t, interT, p.root, &p.interKey.PublicKey, p.rootKey)
	serial++
	leafT := &x509.Certificate{
		SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: "signer " + t.Name(), Organization: []string{"conformance"}},
		NotBefore: notBefore, NotAfter: notAfter,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning},
		BasicConstraintsValid: true,
	}
	p.leaf = issue(t, leafT, p.inter, &p.leafKey.PublicKey, p.interKey)
	return p
}

const imageDigest = "sha256:5d8f1c9b0e3a4f7a9b6c2d1e0f8a7b6c5d4e3f2a1b0c9d8e7f6a5b4c3d2e1f0a"

type signOpts struct {
	digest   string
	size     int64
	scheme   signature.SigningScheme
	signedAt time.Time
	expiry   time.Time
	content  string
}

func (o signOpts) payload() []byte {
	if o.digest == "" {
		o.digest = imageDigest
	}
	b, _ := json.Marshal(map[string]any{"targetArtifact": map[string]any{
		"mediaType": "application/vnd.oci.image.manifest.v1+json", "digest": o.digest, "size": 1234,
	}})
	return b
}

// signed is a Notation signature of the image, as the library writes it.
func (p pki) signed(t *testing.T, mediaType string, o signOpts) []byte {
	t.Helper()
	signer, err := signature.NewLocalSigner([]*x509.Certificate{p.leaf, p.inter, p.root}, p.leafKey)
	if err != nil {
		t.Fatal(err)
	}
	env, err := signature.NewEnvelope(mediaType)
	if err != nil {
		t.Fatal(err)
	}
	if o.scheme == "" {
		o.scheme = signature.SigningSchemeX509
	}
	if o.signedAt.IsZero() {
		o.signedAt = epoch.Add(24 * time.Hour)
	}
	contentType := PayloadMediaType
	if o.content != "" {
		contentType = o.content
	}
	raw, err := env.Sign(&signature.SignRequest{
		Payload:       signature.Payload{ContentType: contentType, Content: o.payload()},
		Signer:        signer,
		SigningTime:   o.signedAt,
		Expiry:        o.expiry,
		SigningScheme: o.scheme,
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

var now = epoch.AddDate(0, 6, 0)

func TestVerify_ASignatureFromATrustedCertificate(t *testing.T) {
	p := newPKI(t, epoch, epoch.AddDate(1, 0, 0))
	for _, mediaType := range []string{MediaTypeJWS, MediaTypeCOSE} {
		raw := p.signed(t, mediaType, signOpts{})

		// Trusted from the root, the intermediate or the signing certificate
		// itself: whichever is registered, and the one nearest the signer is the
		// one it is trusted from.
		for name, tc := range map[string]struct {
			trusted []*x509.Certificate
			want    int
		}{
			"root":         {[]*x509.Certificate{p.root}, 0},
			"intermediate": {[]*x509.Certificate{p.inter}, 0},
			"leaf":         {[]*x509.Certificate{p.leaf}, 0},
			"second":       {[]*x509.Certificate{newPKI(t, epoch, epoch.AddDate(1, 0, 0)).root, p.root}, 1},
		} {
			got, err := Verify(mediaType, raw, tc.trusted, Target{Digest: imageDigest, Size: 1234}, now)
			if err != nil || got.Trusted != tc.want || got.SigningScheme != "notary.x509" {
				t.Errorf("%s as %s: %+v, %v", name, mediaType, got, err)
			}
		}
	}
}

func TestVerify_ASignatureNoTrustedCertificateVouchesFor(t *testing.T) {
	p := newPKI(t, epoch, epoch.AddDate(1, 0, 0))
	other := newPKI(t, epoch, epoch.AddDate(1, 0, 0))
	raw := p.signed(t, MediaTypeJWS, signOpts{})
	_, err := Verify(MediaTypeJWS, raw, []*x509.Certificate{other.root, other.leaf}, Target{Digest: imageDigest}, now)
	if !errors.Is(err, ErrUntrusted) || errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrUntrusted and not ErrInvalid", err)
	}
	if _, err := Verify(MediaTypeJWS, raw, nil, Target{Digest: imageDigest}, now); !errors.Is(err, ErrUntrusted) {
		t.Fatalf("no trusted certificate: %v", err)
	}
}

func TestVerify_FindsWhatIsWrongWithASignature(t *testing.T) {
	p := newPKI(t, epoch, epoch.AddDate(1, 0, 0))
	trusted := []*x509.Certificate{p.root}
	ok := p.signed(t, MediaTypeJWS, signOpts{})

	for _, tc := range []struct {
		name      string
		mediaType string
		raw       []byte
		target    Target
		when      time.Time
	}{
		{"about another image", MediaTypeJWS, ok, Target{Digest: "sha256:" + "ab" + imageDigest[9:]}, now},
		{"about an image of another size", MediaTypeJWS, ok, Target{Digest: imageDigest, Size: 99}, now},
		{"not a Notation payload", MediaTypeJWS, p.signed(t, MediaTypeJWS, signOpts{content: "application/json"}), Target{Digest: imageDigest}, now},
		{"expired", MediaTypeJWS, p.signed(t, MediaTypeJWS, signOpts{expiry: epoch.AddDate(0, 3, 0)}), Target{Digest: imageDigest}, now},
		{"the chain expired since", MediaTypeJWS, ok, Target{Digest: imageDigest}, epoch.AddDate(2, 0, 0)},
		{"the chain not yet valid", MediaTypeJWS, ok, Target{Digest: imageDigest}, epoch.Add(-time.Hour)},
		{"malformed", MediaTypeJWS, []byte(`{"protected":`), Target{Digest: imageDigest}, now},
		{"an envelope type nobody registered", "application/x-other", ok, Target{Digest: imageDigest}, now},
	} {
		if _, err := Verify(tc.mediaType, tc.raw, trusted, tc.target, tc.when); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", tc.name, err)
		}
	}
}

// An altered envelope is not the one that was signed.
func TestVerify_AnAlteredEnvelopeIsInvalid(t *testing.T) {
	p := newPKI(t, epoch, epoch.AddDate(1, 0, 0))
	raw := p.signed(t, MediaTypeJWS, signOpts{})
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	doc["signature"] = "AAAA" + doc["signature"].(string)[4:]
	altered, _ := json.Marshal(doc)
	if _, err := Verify(MediaTypeJWS, altered, []*x509.Certificate{p.root}, Target{Digest: imageDigest}, now); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
}

// Under the signing authority scheme the signing time is the authority's word,
// so a chain is judged at that time: a signature made while the certificate was
// valid still holds after it expired. (The library refuses to make, and to
// accept, one whose signing time is outside the chain's validity.)
func TestVerify_ASigningAuthoritySignatureIsJudgedAtItsSigningTime(t *testing.T) {
	p := newPKI(t, epoch, epoch.AddDate(0, 3, 0))
	trusted := []*x509.Certificate{p.root}
	later := epoch.AddDate(2, 0, 0)

	inside := p.signed(t, MediaTypeJWS, signOpts{scheme: signature.SigningSchemeX509SigningAuthority, signedAt: epoch.AddDate(0, 1, 0)})
	got, err := Verify(MediaTypeJWS, inside, trusted, Target{Digest: imageDigest}, later)
	if err != nil || got.SigningScheme != "notary.x509.signingAuthority" {
		t.Fatalf("signed while valid, checked later: %+v, %v", got, err)
	}

	// The ordinary scheme has no authentic time, so it is judged now and fails.
	plain := p.signed(t, MediaTypeJWS, signOpts{signedAt: epoch.AddDate(0, 1, 0)})
	if _, err := Verify(MediaTypeJWS, plain, trusted, Target{Digest: imageDigest}, later); !errors.Is(err, ErrInvalid) {
		t.Fatalf("the ordinary scheme, checked after expiry: %v", err)
	}
}
