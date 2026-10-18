package oci

import (
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/notaryproject/notation-core-go/signature"

	"github.com/kurra-dev/kurra/internal/notationverify"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// notationPKI is a root and a signing certificate, with the signing key.
type notationPKI struct {
	root, leaf *x509.Certificate
	leafKey    *ecdsa.PrivateKey
}

func newNotationPKI(t *testing.T, notAfter time.Time) notationPKI {
	t.Helper()
	rootKey, leafKey := newKey(t), newKey(t)
	issue := func(tmpl, parent *x509.Certificate, pub *ecdsa.PublicKey) *x509.Certificate {
		der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, pub, rootKey)
		if err != nil {
			t.Fatal(err)
		}
		c, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	start := time.Now().Add(-48 * time.Hour)
	rootT := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "root " + t.Name(), Organization: []string{"test"}},
		NotBefore: start, NotAfter: time.Now().AddDate(10, 0, 0),
		IsCA: true, BasicConstraintsValid: true, MaxPathLen: 1,
		KeyUsage: x509.KeyUsageCertSign,
	}
	root := issue(rootT, rootT, &rootKey.PublicKey)
	leafT := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "signer " + t.Name(), Organization: []string{"test"}},
		NotBefore: start, NotAfter: notAfter,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning},
		BasicConstraintsValid: true,
	}
	return notationPKI{root: root, leaf: issue(leafT, root, &leafKey.PublicKey), leafKey: leafKey}
}

// envelope is what `notation sign` writes for the image with that digest.
func (p notationPKI) envelope(t *testing.T, mediaType, imageDigest string, size int) []byte {
	t.Helper()
	signer, err := signature.NewLocalSigner([]*x509.Certificate{p.leaf, p.root}, p.leafKey)
	if err != nil {
		t.Fatal(err)
	}
	env, err := signature.NewEnvelope(mediaType)
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(map[string]any{"targetArtifact": map[string]any{
		"mediaType": "application/vnd.oci.image.manifest.v1+json", "digest": imageDigest, "size": size,
	}})
	raw, err := env.Sign(&signature.SignRequest{
		Payload:       signature.Payload{ContentType: notationverify.PayloadMediaType, Content: payload},
		Signer:        signer,
		SigningTime:   time.Now().Add(-time.Hour),
		SigningScheme: signature.SigningSchemeX509,
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// certKeys registers certificates on a mirror, as a Notation key each.
func certKeys(certs ...*x509.Certificate) signingkeys.Provider {
	var keys []signingkeys.Key
	for _, c := range certs {
		keys = append(keys, signingkeys.Key{
			KeyType:     signingkeys.KeyTypeNotation,
			PublicKey:   string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})),
			Fingerprint: fmt.Sprintf("%X", c.Raw[:32]), // distinct per certificate; not read here
		})
	}
	return func(context.Context) ([]signingkeys.Key, error) { return keys, nil }
}

// attachSignature publishes an envelope as a Notation referrer of image.
func (r *referrerRegistry) attachSignature(image, subject string, envelope []byte, mediaType string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	blobDigest := digestOf(envelope)
	r.blobs[blobDigest] = envelope
	empty := []byte("{}")
	manifest, _ := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.oci.image.manifest.v1+json",
		"artifactType":  notationArtifactType,
		"config":        map[string]any{"mediaType": "application/vnd.oci.empty.v1+json", "digest": digestOf(empty), "size": len(empty)},
		"layers":        []any{map[string]any{"mediaType": mediaType, "digest": blobDigest, "size": len(envelope)}},
		"subject":       map[string]any{"mediaType": "application/vnd.oci.image.manifest.v1+json", "digest": subject, "size": 100},
	})
	d := digestOf(manifest)
	r.manifests[d] = manifest
	r.referrers[image] = append(r.referrers[image], referrerDescriptor{MediaType: "application/vnd.oci.image.manifest.v1+json", Digest: d, ArtifactType: notationArtifactType})
}

func verifyOf(a *Adapter, digest string, t *testing.T) registry.Verification {
	t.Helper()
	return a.VerifyContent(context.Background(), imageArtOf("docker", digest), writeManifest(t, imageManifest))
}

func TestVerifyContent_ANotationSignatureFromARegisteredCertificate(t *testing.T) {
	digest := digestOf(imageManifest)
	p := newNotationPKI(t, time.Now().AddDate(1, 0, 0))
	for _, mediaType := range []string{notationverify.MediaTypeJWS, notationverify.MediaTypeCOSE} {
		for name, api := range map[string]bool{"through the referrers API": true, "through the fallback tag": false} {
			t.Run(mediaType+" "+name, func(t *testing.T) {
				r := newReferrerRegistry(t, api)
				r.attachSignature(digest, digest, p.envelope(t, mediaType, digest, len(imageManifest)), mediaType)

				v := verifyOf(r.adapter(certKeys(p.root)), digest, t)
				if v.State != registry.VerificationVerified || v.Scheme != registry.SchemeSignature || len(v.KeyID) != 64 || v.Reason != reasonNotationRevocation {
					t.Fatalf("verify = %+v", v)
				}
			})
		}
	}
}

func TestVerifyContent_FindsWhatIsWrongWithANotationSignature(t *testing.T) {
	digest := digestOf(imageManifest)
	good := newNotationPKI(t, time.Now().AddDate(1, 0, 0))
	other := newNotationPKI(t, time.Now().AddDate(1, 0, 0))
	expired := newNotationPKI(t, time.Now().Add(-time.Hour)) // signed an hour ago, valid until then

	const jws = notationverify.MediaTypeJWS
	for _, tc := range []struct {
		name     string
		envelope func() []byte
		state    registry.VerificationState
	}{
		{"from a certificate the mirror does not hold", func() []byte { return other.envelope(t, jws, digest, len(imageManifest)) }, registry.VerificationUnverifiable},
		{"about another image", func() []byte { return good.envelope(t, jws, digestOf([]byte("another")), len(imageManifest)) }, registry.VerificationInvalid},
		{"about an image of another size", func() []byte { return good.envelope(t, jws, digest, len(imageManifest)+1) }, registry.VerificationInvalid},
		{"from a certificate that has expired", func() []byte { return expired.envelope(t, jws, digest, len(imageManifest)) }, registry.VerificationInvalid},
		{"malformed", func() []byte { return []byte(`{"protected":`) }, registry.VerificationInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newReferrerRegistry(t, true)
			r.attachSignature(digest, digest, tc.envelope(), jws)
			keys := certKeys(good.root, expired.root)
			if tc.name == "from a certificate that has expired" {
				keys = certKeys(expired.root)
			}
			v := verifyOf(r.adapter(keys), digest, t)
			if v.State != tc.state || v.Reason == "" {
				t.Fatalf("verify = %+v, want %s with a reason", v, tc.state)
			}
		})
	}
}

func TestVerifyContent_AnImageWithNoNotationSignatureIsUnsigned(t *testing.T) {
	digest := digestOf(imageManifest)
	p := newNotationPKI(t, time.Now().AddDate(1, 0, 0))
	r := newReferrerRegistry(t, true)
	if v := verifyOf(r.adapter(certKeys(p.root)), digest, t); v.State != registry.VerificationUnsigned {
		t.Fatalf("verify = %+v", v)
	}
}

// A mirror with no Notation certificate does not look for Notation signatures.
func TestVerifyContent_NoNotationCertificatesMeansNoNotationLookup(t *testing.T) {
	digest, key := digestOf(imageManifest), newKey(t)
	r := newReferrerRegistry(t, true)
	v := verifyOf(r.adapter(keysOf(t, key)), digest, t)
	if v.State != registry.VerificationUnsigned {
		t.Fatalf("verify = %+v", v)
	}
	for _, req := range r.saw() {
		if strings.Contains(req, "notary") {
			t.Fatalf("looked for a Notation signature: %v", r.saw())
		}
	}

	// And with neither kind of key the registry signature cannot be judged.
	none := func(context.Context) ([]signingkeys.Key, error) { return nil, nil }
	if v := verifyOf(r.adapter(none), digest, t); v.State != registry.VerificationUnverifiable || v.Reason != reasonNoKeysAtAll {
		t.Fatalf("verify = %+v", v)
	}
}

// An image signed with either kind of key is verified, whatever the other says.
func TestVerifyContent_EitherKindOfSignatureVerifies(t *testing.T) {
	digest := digestOf(imageManifest)
	p, cosign := newNotationPKI(t, time.Now().AddDate(1, 0, 0)), newKey(t)
	both := func(context.Context) ([]signingkeys.Key, error) {
		ns, _ := certKeys(p.root)(context.Background())
		cs, _ := keysOf(t, cosign)(context.Background())
		return append(ns, cs...), nil
	}

	r := newReferrerRegistry(t, true)
	r.attachSignature(digest, digest, p.envelope(t, notationverify.MediaTypeJWS, digest, 0), notationverify.MediaTypeJWS)
	if v := verifyOf(r.adapter(both), digest, t); v.State != registry.VerificationVerified {
		t.Fatalf("Notation only: %+v", v)
	}

	r = newReferrerRegistry(t, true)
	r.attach(digest, digest, keyedBundleOf(t, cosign, digest, cosignSignPredicate), bundleArtifactType)
	if v := verifyOf(r.adapter(both), digest, t); v.State != registry.VerificationVerified {
		t.Fatalf("cosign only: %+v", v)
	}

	// A signature of one kind that does not hold up outweighs another's silence.
	r = newReferrerRegistry(t, true)
	r.attachSignature(digest, digestOf([]byte("another")), p.envelope(t, notationverify.MediaTypeJWS, digest, 0), notationverify.MediaTypeJWS)
	r.attachSignature(digest, digest, p.envelope(t, notationverify.MediaTypeJWS, digestOf([]byte("another")), 0), notationverify.MediaTypeJWS)
	if v := verifyOf(r.adapter(both), digest, t); v.State != registry.VerificationInvalid {
		t.Fatalf("a signature of another image: %+v", v)
	}
}

// The referrers answer is asked for once per artifact type with the API, and
// only the first request falls back to the tag.
func TestVerifyContent_NotationAndCosignBundlesAreAskedForByTheirOwnTypes(t *testing.T) {
	digest := digestOf(imageManifest)
	p, cosign := newNotationPKI(t, time.Now().AddDate(1, 0, 0)), newKey(t)
	keys := func(context.Context) ([]signingkeys.Key, error) {
		ns, _ := certKeys(p.root)(context.Background())
		cs, _ := keysOf(t, cosign)(context.Background())
		return append(ns, cs...), nil
	}
	r := newReferrerRegistry(t, true)
	verifyOf(r.adapter(keys), digest, t)
	var asked []string
	for _, req := range r.saw() {
		if strings.Contains(req, "/referrers/") {
			asked = append(asked, req)
		}
	}
	if len(asked) != 2 {
		t.Fatalf("referrers requests = %v, want one per artifact type", asked)
	}

	// With no API, the tag is read once for both.
	r = newReferrerRegistry(t, false)
	r.attachSignature(digest, digest, p.envelope(t, notationverify.MediaTypeJWS, digest, 0), notationverify.MediaTypeJWS)
	if v := verifyOf(r.adapter(keys), digest, t); v.State != registry.VerificationVerified {
		t.Fatalf("through the fallback tag: %+v", v)
	}
	tagReads := 0
	for _, req := range r.saw() {
		if strings.HasPrefix(req, "GET ") && strings.Contains(req, "/manifests/sha256-") {
			tagReads++
		}
	}
	if tagReads != 1 {
		t.Fatalf("the fallback tag was read %d times", tagReads)
	}
}

func TestVerifyContent_AnErrorAskingForNotationSignaturesIsNotAVerdict(t *testing.T) {
	digest := digestOf(imageManifest)
	p := newNotationPKI(t, time.Now().AddDate(1, 0, 0))
	for _, code := range []int{http.StatusInternalServerError, http.StatusForbidden, http.StatusTooManyRequests} {
		r := newReferrerRegistry(t, true)
		r.status = code
		if v := verifyOf(r.adapter(certKeys(p.root)), digest, t); v.State != registry.VerificationUnverifiable {
			t.Fatalf("status %d: %+v", code, v)
		}
	}
}

// What is read from a referrer is held to what the registry said it was.
func TestVerifyContent_NotationReferrersThatAreNotSignaturesOfThisImageAreIgnored(t *testing.T) {
	digest := digestOf(imageManifest)
	p := newNotationPKI(t, time.Now().AddDate(1, 0, 0))
	const jws = notationverify.MediaTypeJWS
	good := p.envelope(t, jws, digest, 0)

	r := newReferrerRegistry(t, true)
	r.attachSignature(digest, digestOf([]byte("another image")), good, jws) // names another subject
	r.attachSignature(digest, digest, good, "application/octet-stream")     // not an envelope type
	oversize := make([]byte, maxNotationEnvelopeBytes+1)
	r.attachSignature(digest, digest, oversize, jws)

	if v := verifyOf(r.adapter(certKeys(p.root)), digest, t); v.State != registry.VerificationUnsigned {
		t.Fatalf("verify = %+v, want unsigned", v)
	}
}

func TestVerifyContent_OnlyTheFirstNotationSignaturesOfAnImageAreRead(t *testing.T) {
	digest := digestOf(imageManifest)
	good, other := newNotationPKI(t, time.Now().AddDate(1, 0, 0)), newNotationPKI(t, time.Now().AddDate(1, 0, 0))
	const jws = notationverify.MediaTypeJWS
	r := newReferrerRegistry(t, true)
	for i := 0; i < maxNotationSignatures; i++ {
		r.attachSignature(digest, digest, other.envelope(t, jws, digest, 0), jws)
	}
	r.attachSignature(digest, digest, good.envelope(t, jws, digest, 0), jws) // one past the bound

	if v := verifyOf(r.adapter(certKeys(good.root)), digest, t); v.State == registry.VerificationVerified {
		t.Fatalf("a signature past the bound was read: %+v", v)
	}
}
