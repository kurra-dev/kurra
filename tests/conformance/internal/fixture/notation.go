package fixture

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"time"

	"github.com/notaryproject/notation-core-go/signature"
	_ "github.com/notaryproject/notation-core-go/signature/jws" // registers the JWS envelope
)

// Notation signs an image with a certificate chain, and a mirror trusts the
// certificate it is given. The suite has two chains, each a CA and a signing
// certificate: the one a mirror is given the CA of, and one it is not. The test
// and the fixture are different processes, so the certificates are fixed (valid
// until 2125) and the keys derived from fixed seeds. They were made with a
// P-256 key from sha256("conformance notation key <set> ca" and "... signer"),
// and sign nothing outside the suite.
const (
	notationTrustedCA = `-----BEGIN CERTIFICATE-----
MIIBzjCCAXSgAwIBAgIBCjAKBggqhkjOPQQDAjBMMRowGAYDVQQKExFrdXJyYSBj
b25mb3JtYW5jZTEuMCwGA1UEAxMla3VycmEgY29uZm9ybWFuY2UgTm90YXRpb24g
dHJ1c3RlZCBDQTAgFw0yNjAxMDEwMDAwMDBaGA8yMTI1MDEwMTAwMDAwMFowTDEa
MBgGA1UEChMRa3VycmEgY29uZm9ybWFuY2UxLjAsBgNVBAMTJWt1cnJhIGNvbmZv
cm1hbmNlIE5vdGF0aW9uIHRydXN0ZWQgQ0EwWTATBgcqhkjOPQIBBggqhkjOPQMB
BwNCAAQmT+Xm/YNJ2CJ6XoPUE1fCGS+pVbO0Og4TxnZ30LpwJnN2GOqT/WeA9ECs
809DGCoR7oOOlJluUNgebtmu6kU3o0UwQzAOBgNVHQ8BAf8EBAMCAgQwEgYDVR0T
AQH/BAgwBgEB/wIBATAdBgNVHQ4EFgQUC+qauhgW15oV1BIn25mIX5LSCUswCgYI
KoZIzj0EAwIDSAAwRQIgKce7mRVFW7AA167Qraee+1xmRcSpne92iddb9N6n300C
IQDB4j274G/u1Vl2Nqt5QW7mR/WrT9/3pfgVAgmkgop+9Q==
-----END CERTIFICATE-----
`
	notationTrustedSigner = `-----BEGIN CERTIFICATE-----
MIIB4jCCAYmgAwIBAgIBFDAKBggqhkjOPQQDAjBMMRowGAYDVQQKExFrdXJyYSBj
b25mb3JtYW5jZTEuMCwGA1UEAxMla3VycmEgY29uZm9ybWFuY2UgTm90YXRpb24g
dHJ1c3RlZCBDQTAgFw0yNjAxMDEwMDAwMDBaGA8yMTI1MDEwMTAwMDAwMFowUDEa
MBgGA1UEChMRa3VycmEgY29uZm9ybWFuY2UxMjAwBgNVBAMTKWt1cnJhIGNvbmZv
cm1hbmNlIE5vdGF0aW9uIHRydXN0ZWQgc2lnbmVyMFkwEwYHKoZIzj0CAQYIKoZI
zj0DAQcDQgAEyqQJ40+k6ycnTn0f5k7VBEic0G96OXpq3v1SUcknU05O6ePM88mp
qyjMNuiXqn34su29dSy4z8d6iacESDjH8qNWMFQwDgYDVR0PAQH/BAQDAgeAMBMG
A1UdJQQMMAoGCCsGAQUFBwMDMAwGA1UdEwEB/wQCMAAwHwYDVR0jBBgwFoAUC+qa
uhgW15oV1BIn25mIX5LSCUswCgYIKoZIzj0EAwIDRwAwRAIgcoWWyno6f0KLgz4z
Pa6H1A5wEVIeyvAsPMTMy6vLKkECIHcZRBIVzV9ZLdSIe7pw+qbDKq5fqjN9yak6
nnsSDCO5
-----END CERTIFICATE-----
`
	notationOtherCA = `-----BEGIN CERTIFICATE-----
MIIByzCCAXCgAwIBAgIBCzAKBggqhkjOPQQDAjBKMRowGAYDVQQKExFrdXJyYSBj
b25mb3JtYW5jZTEsMCoGA1UEAxMja3VycmEgY29uZm9ybWFuY2UgTm90YXRpb24g
b3RoZXIgQ0EwIBcNMjYwMTAxMDAwMDAwWhgPMjEyNTAxMDEwMDAwMDBaMEoxGjAY
BgNVBAoTEWt1cnJhIGNvbmZvcm1hbmNlMSwwKgYDVQQDEyNrdXJyYSBjb25mb3Jt
YW5jZSBOb3RhdGlvbiBvdGhlciBDQTBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IA
BEDuoh/HT2Qq6p6cEVKe+hrZcg2YsaqcNetafwFnQxqXUW9CYyKIkmGLXtLYQHk/
WwxY6KlMiYJW2b7jNllQVwmjRTBDMA4GA1UdDwEB/wQEAwICBDASBgNVHRMBAf8E
CDAGAQH/AgEBMB0GA1UdDgQWBBRjWoGSOB2Q7rA+mNtrgaWfMy/sBTAKBggqhkjO
PQQDAgNJADBGAiEAk9Z3XN76F+QtGIzCIGIOS02vfi5lrPI2VCgdW/EwaAgCIQCj
BoIpPlZbYSPbRu1JVyX0EsmI//jywiVjRGfSZvGp7g==
-----END CERTIFICATE-----
`
	notationOtherSigner = `-----BEGIN CERTIFICATE-----
MIIB4DCCAYWgAwIBAgIBFTAKBggqhkjOPQQDAjBKMRowGAYDVQQKExFrdXJyYSBj
b25mb3JtYW5jZTEsMCoGA1UEAxMja3VycmEgY29uZm9ybWFuY2UgTm90YXRpb24g
b3RoZXIgQ0EwIBcNMjYwMTAxMDAwMDAwWhgPMjEyNTAxMDEwMDAwMDBaME4xGjAY
BgNVBAoTEWt1cnJhIGNvbmZvcm1hbmNlMTAwLgYDVQQDEydrdXJyYSBjb25mb3Jt
YW5jZSBOb3RhdGlvbiBvdGhlciBzaWduZXIwWTATBgcqhkjOPQIBBggqhkjOPQMB
BwNCAAQ4H99wD1eu/KDh8jRWudc4KEchOcxROdj7zrvHJU1gHeoXwYijuvtTdoFn
eHym5NU6OsqY12/o+/4p5qQUarA/o1YwVDAOBgNVHQ8BAf8EBAMCB4AwEwYDVR0l
BAwwCgYIKwYBBQUHAwMwDAYDVR0TAQH/BAIwADAfBgNVHSMEGDAWgBRjWoGSOB2Q
7rA+mNtrgaWfMy/sBTAKBggqhkjOPQQDAgNJADBGAiEA//FeG9lKwoKGsoXtGfUw
v4edC41OtheUb/QIHu9IL8MCIQCZ78s3M5wBYgpxE5cWmfiCjHFl9SI0X3iYDt7B
MWU+NA==
-----END CERTIFICATE-----
`
)

// NotationCACertificate is the CA a mirror is given to trust the Notation
// signatures of the suite's images.
func NotationCACertificate() string { return notationTrustedCA }

// notationSigner is the key and chain of one of the suite's two signers.
func notationSigner(trusted bool) (signature.LocalSigner, error) {
	set, ca, leaf := "other", notationOtherCA, notationOtherSigner
	if trusted {
		set, ca, leaf = "trusted", notationTrustedCA, notationTrustedSigner
	}
	scalar := sha256.Sum256([]byte("conformance notation key " + set + " signer"))
	key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), scalar[:])
	if err != nil {
		return nil, err
	}
	var chain []*x509.Certificate
	for _, p := range []string{leaf, ca} {
		block, _ := pem.Decode([]byte(p))
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, err
		}
		chain = append(chain, c)
	}
	return signature.NewLocalSigner(chain, key)
}

// notationEnvelope is the JWS `notation sign` writes for the image with that
// manifest.
func notationEnvelope(trusted bool, manifestDigest string, manifestSize int) []byte {
	signer, err := notationSigner(trusted)
	if err != nil {
		panic(err)
	}
	env, err := signature.NewEnvelope("application/jose+json")
	if err != nil {
		panic(err)
	}
	payload, err := json.Marshal(map[string]any{"targetArtifact": map[string]any{
		"mediaType": "application/vnd.oci.image.manifest.v1+json", "digest": manifestDigest, "size": manifestSize,
	}})
	if err != nil {
		panic(err)
	}
	raw, err := env.Sign(&signature.SignRequest{
		Payload:       signature.Payload{ContentType: "application/vnd.cncf.notary.payload.v1+json", Content: payload},
		Signer:        signer,
		SigningTime:   time.Now().Add(-time.Minute),
		SigningScheme: signature.SigningSchemeX509,
	})
	if err != nil {
		panic(err)
	}
	return raw
}
