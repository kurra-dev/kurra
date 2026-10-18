// Package sigstoretest is a small Sigstore of the suite's own: a Fulcio-style
// CA, a certificate-transparency log and a Rekor log, with keys made here. It
// issues the trust root document a registry is configured with and signs
// bundles that verify against it, the way a build on GitHub Actions does with
// Sigstore's public instance, whose private keys nobody outside holds.
package sigstoretest

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/url"
	"sync"
	"time"

	ct "github.com/google/certificate-transparency-go"
	"github.com/google/certificate-transparency-go/tls"
	ctx509 "github.com/google/certificate-transparency-go/x509"
	"github.com/sigstore/sigstore-go/pkg/root"
)

// Identity is who a bundle says built the artifact.
type Identity struct {
	// Workflow is the workflow the signing certificate names, the way GitHub
	// Actions writes it: "<repository URL>/.github/workflows/<file>@<ref>".
	Workflow string
	// Repository, Ref and Run are the source repository URL, its ref, and the
	// URL of the run.
	Repository, Ref, Run string
}

// DefaultIdentity is the build a bundle names unless a scenario says otherwise.
var DefaultIdentity = Identity{
	Workflow:   "https://github.com/conformance/widget/.github/workflows/release.yml@refs/heads/main",
	Repository: "https://github.com/conformance/widget",
	Ref:        "refs/heads/main",
	Run:        "https://github.com/conformance/widget/actions/runs/1",
}

const issuer = "https://token.actions.githubusercontent.com"

// Authority is one instance of the suite's Sigstore.
type Authority struct {
	rootCert, interCert *x509.Certificate
	interKey            *ecdsa.PrivateKey
	ctKey, rekorKey     *ecdsa.PrivateKey
	base                time.Time
}

var (
	sharedOnce sync.Once
	shared     [2]*Authority
	sharedErr  error
)

// Shared returns the suite's two Authorities: the one a scenario gives a
// registry as its trust root, and another no registry trusts. They are the same
// in every process, because the harness that configures a registry and the
// fixture that signs for it are not one process.
func Shared() (trusted, untrusted *Authority, err error) {
	sharedOnce.Do(func() {
		for i, seed := range []string{"conformance-trusted", "conformance-untrusted"} {
			if shared[i], sharedErr = New(seed); sharedErr != nil {
				return
			}
		}
	})
	return shared[0], shared[1], sharedErr
}

// signedAt is the date everything an Authority signs is dated from: long past,
// so a bundle is valid however late it is checked, and fixed, so every process
// that makes the Authority for a seed makes the same one.
var signedAt = time.Date(2026, time.September, 1, 0, 0, 0, 0, time.UTC)

// New makes the Authority for seed: its keys follow from the seed, and so does
// everything a registry is given of it. Two Authorities of one seed are one
// Sigstore.
func New(seed string) (*Authority, error) {
	a := &Authority{base: signedAt}
	rootKey, err := seededKey(seed, "root")
	if err != nil {
		return nil, err
	}
	if a.interKey, err = seededKey(seed, "intermediate"); err != nil {
		return nil, err
	}
	if a.ctKey, err = seededKey(seed, "ctlog"); err != nil {
		return nil, err
	}
	if a.rekorKey, err = seededKey(seed, "rekor"); err != nil {
		return nil, err
	}
	rootTmpl := &x509.Certificate{
		SerialNumber:          seededSerial(seed, "root"),
		Subject:               pkix.Name{CommonName: "conformance sigstore root"},
		NotBefore:             a.base.Add(-48 * time.Hour),
		NotAfter:              a.base.Add(10 * 365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            1,
	}
	if a.rootCert, err = sign(rootTmpl, rootTmpl, &rootKey.PublicKey, rootKey); err != nil {
		return nil, err
	}
	interTmpl := &x509.Certificate{
		SerialNumber:          seededSerial(seed, "intermediate"),
		Subject:               pkix.Name{CommonName: "conformance sigstore intermediate"},
		NotBefore:             a.base.Add(-48 * time.Hour),
		NotAfter:              a.base.Add(10 * 365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            0,
	}
	if a.interCert, err = sign(interTmpl, a.rootCert, &a.interKey.PublicKey, rootKey); err != nil {
		return nil, err
	}
	return a, nil
}

func key() (*ecdsa.PrivateKey, error) { return ecdsa.GenerateKey(elliptic.P256(), rand.Reader) }

// seededKey is the P-256 key that follows from seed and role: the same in every
// process, which is the whole point, and no secret.
func seededKey(seed, role string) (*ecdsa.PrivateKey, error) {
	sum := sha256.Sum256([]byte(seed + "/" + role))
	n := elliptic.P256().Params().N
	d := new(big.Int).SetBytes(sum[:])
	d.Mod(d, new(big.Int).Sub(n, big.NewInt(1)))
	d.Add(d, big.NewInt(1))
	return ecdsa.ParseRawPrivateKey(elliptic.P256(), d.FillBytes(make([]byte, 32)))
}

// seededSerial is the certificate serial that follows from seed and role.
func seededSerial(seed, role string) *big.Int {
	sum := sha256.Sum256([]byte(seed + "/serial/" + role))
	return new(big.Int).SetBytes(sum[:16])
}

func serial() *big.Int {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 100))
	if err != nil {
		panic(err)
	}
	return n
}

func sign(tmpl, parent *x509.Certificate, pub crypto.PublicKey, signer crypto.Signer) (*x509.Certificate, error) {
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, pub, signer)
	if err != nil {
		return nil, err
	}
	return x509.ParseCertificate(der)
}

// logID is the SHA-256 of a log's PKIX public key.
func logID(pub crypto.PublicKey) ([]byte, error) {
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(der)
	return sum[:], nil
}

// TrustedRootJSON is the trust root document that makes a registry trust this
// Authority and nothing else.
func (a *Authority) TrustedRootJSON() ([]byte, error) {
	ctID, err := logID(a.ctKey.Public())
	if err != nil {
		return nil, err
	}
	rekorID, err := logID(a.rekorKey.Public())
	if err != nil {
		return nil, err
	}
	start := a.base.Add(-48 * time.Hour)
	tr, err := root.NewTrustedRoot(root.TrustedRootMediaType01,
		[]root.CertificateAuthority{&root.FulcioCertificateAuthority{
			Root:                a.rootCert,
			Intermediates:       []*x509.Certificate{a.interCert},
			ValidityPeriodStart: start,
			URI:                 "https://fulcio.conformance.test",
		}},
		map[string]*root.TransparencyLog{hex.EncodeToString(ctID): {
			BaseURL: "https://ctfe.conformance.test", ID: ctID, ValidityPeriodStart: start,
			HashFunc: crypto.SHA256, PublicKey: a.ctKey.Public(),
		}},
		nil,
		map[string]*root.TransparencyLog{hex.EncodeToString(rekorID): {
			BaseURL: "https://rekor.conformance.test", ID: rekorID, ValidityPeriodStart: start,
			HashFunc: crypto.SHA256, PublicKey: a.rekorKey.Public(), SignatureHashFunc: crypto.SHA256,
		}})
	if err != nil {
		return nil, err
	}
	return tr.MarshalJSON()
}

// oidExt is a Fulcio certificate extension holding a UTF-8 string.
func oidExt(last int, v string) pkix.Extension {
	der, err := asn1.MarshalWithParams(v, "utf8")
	if err != nil {
		panic(err)
	}
	return pkix.Extension{Id: asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 57264, 1, last}, Value: der}
}

// leaf issues the certificate a build signs with: its identity in the
// certificate, short-lived, and with a signed certificate timestamp from the
// CT log embedded.
func (a *Authority) leaf(id Identity, pub crypto.PublicKey) (*x509.Certificate, error) {
	u, err := url.Parse(id.Workflow)
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial(),
		NotBefore:    a.base,
		NotAfter:     a.base.Add(10 * time.Minute),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning},
		URIs:         []*url.URL{u},
		ExtraExtensions: []pkix.Extension{
			{Id: asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 57264, 1, 1}, Value: []byte(issuer)},
			oidExt(8, issuer),
			oidExt(9, id.Workflow),
			oidExt(12, id.Repository),
			oidExt(14, id.Ref),
			oidExt(21, id.Run),
		},
	}
	// The log signs the certificate as it is without the timestamp. Issue it
	// once carrying a placeholder to ask the CT library for exactly what a
	// verifier reconstructs, sign that, and issue it again carrying the
	// timestamp: the two differ in nothing the log signed.
	placeholder := sctExtension([]byte{0})
	tmpl.ExtraExtensions = append(tmpl.ExtraExtensions, placeholder)
	probe, err := sign(tmpl, a.interCert, pub, a.interKey)
	if err != nil {
		return nil, err
	}
	probeCT, err := ctx509.ParseCertificate(probe.Raw)
	if err != nil {
		return nil, err
	}
	interCT, err := ctx509.ParseCertificate(a.interCert.Raw)
	if err != nil {
		return nil, err
	}
	ts := uint64(a.base.Add(time.Minute).UnixMilli())
	leafEntry, err := ct.MerkleTreeLeafForEmbeddedSCT([]*ctx509.Certificate{probeCT, interCT}, ts)
	if err != nil {
		return nil, fmt.Errorf("leaf for sct: %w", err)
	}
	ctID, err := logID(a.ctKey.Public())
	if err != nil {
		return nil, err
	}
	var keyID [32]byte
	copy(keyID[:], ctID)
	sct := ct.SignedCertificateTimestamp{SCTVersion: ct.V1, LogID: ct.LogID{KeyID: keyID}, Timestamp: ts}
	input, err := ct.SerializeSCTSignatureInput(sct, ct.LogEntry{Leaf: *leafEntry})
	if err != nil {
		return nil, fmt.Errorf("sct input: %w", err)
	}
	digest := sha256.Sum256(input)
	sig, err := ecdsa.SignASN1(rand.Reader, a.ctKey, digest[:])
	if err != nil {
		return nil, err
	}
	sct.Signature = ct.DigitallySigned{
		Algorithm: tls.SignatureAndHashAlgorithm{Hash: tls.SHA256, Signature: tls.ECDSA},
		Signature: sig,
	}
	sctBytes, err := tls.Marshal(sct)
	if err != nil {
		return nil, err
	}
	tmpl.ExtraExtensions[len(tmpl.ExtraExtensions)-1] = sctExtension(sctBytes)
	// Issued again, the certificate must keep the serial the log signed.
	return sign(tmpl, a.interCert, pub, a.interKey)
}

// sctExtension is the extension that embeds a list of one signed certificate
// timestamp.
func sctExtension(sct []byte) pkix.Extension {
	list, err := tls.Marshal(ctx509.SignedCertificateTimestampList{SCTList: []ctx509.SerializedSCT{{Val: sct}}})
	if err != nil {
		panic(err)
	}
	der, err := asn1.Marshal(list)
	if err != nil {
		panic(err)
	}
	return pkix.Extension{Id: asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 11129, 2, 4, 2}, Value: der}
}

// pae is the pre-authentication encoding DSSE signs.
func pae(payloadType string, payload []byte) []byte {
	return []byte(fmt.Sprintf("DSSEv1 %d %s %d %s", len(payloadType), payloadType, len(payload), payload))
}

func b64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

// Statement is the in-toto statement a build signs: a SLSA provenance of the
// artifact it names, by a digest of the given algorithm.
func Statement(name, algorithm, digestHex string, id Identity) []byte {
	st := map[string]any{
		"_type":         "https://in-toto.io/Statement/v1",
		"subject":       []any{map[string]any{"name": name, "digest": map[string]string{algorithm: digestHex}}},
		"predicateType": "https://slsa.dev/provenance/v1",
		"predicate": map[string]any{
			"buildDefinition": map[string]any{
				"buildType": "https://slsa-framework.github.io/github-actions-buildtypes/workflow/v1",
				"externalParameters": map[string]any{"workflow": map[string]any{
					"ref": id.Ref, "repository": id.Repository, "path": ".github/workflows/release.yml",
				}},
			},
			"runDetails": map[string]any{"builder": map[string]any{"id": id.Run}},
		},
	}
	out, err := json.Marshal(st)
	if err != nil {
		panic(err)
	}
	return out
}

// logEntry has the Rekor log take body as an entry: the log's id, the time it
// was integrated, and the log's signature over the entry (the signed entry
// timestamp).
func (a *Authority) logEntry(body []byte) (rekorID []byte, integrated int64, set []byte, err error) {
	if rekorID, err = logID(a.rekorKey.Public()); err != nil {
		return nil, 0, nil, err
	}
	integrated = a.base.Add(5 * time.Minute).Unix()
	payload, err := json.Marshal(map[string]any{
		"body":           b64(body),
		"integratedTime": integrated,
		"logID":          hex.EncodeToString(rekorID),
		"logIndex":       0,
	})
	if err != nil {
		return nil, 0, nil, err
	}
	sum := sha256.Sum256(payload)
	if set, err = ecdsa.SignASN1(rand.Reader, a.rekorKey, sum[:]); err != nil {
		return nil, 0, nil, err
	}
	return rekorID, integrated, set, nil
}

// Cosign is a signature in the form cosign publishes on an image's signature
// manifest, each part as the manifest's layer annotation holds it: the
// certificate (PEM), the signature (base64), and the transparency-log entry
// (the "bundle" annotation, JSON).
type Cosign struct {
	Certificate, Signature, Bundle string
}

// CosignSignature signs payload, the simple-signing payload naming an image's
// digest, as a build with identity id does with `cosign sign`, keyless.
func (a *Authority) CosignSignature(id Identity, payload []byte) (Cosign, error) {
	priv, err := key()
	if err != nil {
		return Cosign{}, err
	}
	leaf, err := a.leaf(id, &priv.PublicKey)
	if err != nil {
		return Cosign{}, err
	}
	sum := sha256.Sum256(payload)
	sig, err := ecdsa.SignASN1(rand.Reader, priv, sum[:])
	if err != nil {
		return Cosign{}, err
	}
	leafPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leaf.Raw})
	// The entry Rekor would store for a signature over a digest.
	body, err := json.Marshal(map[string]any{
		"apiVersion": "0.0.1",
		"kind":       "hashedrekord",
		"spec": map[string]any{
			"data":      map[string]any{"hash": map[string]any{"algorithm": "sha256", "value": hex.EncodeToString(sum[:])}},
			"signature": map[string]any{"content": b64(sig), "publicKey": map[string]any{"content": b64(leafPEM)}},
		},
	})
	if err != nil {
		return Cosign{}, err
	}
	rekorID, integrated, set, err := a.logEntry(body)
	if err != nil {
		return Cosign{}, err
	}
	bundle, err := json.Marshal(map[string]any{
		"SignedEntryTimestamp": b64(set),
		"Payload": map[string]any{
			"body": b64(body), "integratedTime": integrated, "logIndex": 0, "logID": hex.EncodeToString(rekorID),
		},
	})
	if err != nil {
		return Cosign{}, err
	}
	return Cosign{Certificate: string(leafPEM), Signature: b64(sig), Bundle: string(bundle)}, nil
}

// Bundle signs statement as a build with identity id and returns the Sigstore
// bundle that carries the signature, the certificate and a transparency-log
// entry.
func (a *Authority) Bundle(id Identity, statement []byte) ([]byte, error) {
	priv, err := key()
	if err != nil {
		return nil, err
	}
	leaf, err := a.leaf(id, &priv.PublicKey)
	if err != nil {
		return nil, err
	}
	const payloadType = "application/vnd.in-toto+json"
	digest := sha256.Sum256(pae(payloadType, statement))
	sig, err := ecdsa.SignASN1(rand.Reader, priv, digest[:])
	if err != nil {
		return nil, err
	}
	envelope := map[string]any{
		"payload":     b64(statement),
		"payloadType": payloadType,
		"signatures":  []any{map[string]any{"sig": b64(sig), "keyid": ""}},
	}
	envelopeJSON, err := json.Marshal(envelope)
	if err != nil {
		return nil, err
	}

	leafPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leaf.Raw})
	envelopeHash := sha256.Sum256(envelopeJSON)
	payloadHash := sha256.Sum256(statement)
	// The entry Rekor would store, in its canonical form (keys sorted).
	body, err := json.Marshal(map[string]any{
		"apiVersion": "0.0.1",
		"kind":       "dsse",
		"spec": map[string]any{
			"envelopeHash": map[string]any{"algorithm": "sha256", "value": hex.EncodeToString(envelopeHash[:])},
			"payloadHash":  map[string]any{"algorithm": "sha256", "value": hex.EncodeToString(payloadHash[:])},
			"signatures":   []any{map[string]any{"signature": b64(sig), "verifier": b64(leafPEM)}},
		},
	})
	if err != nil {
		return nil, err
	}
	rekorID, integrated, set, err := a.logEntry(body)
	if err != nil {
		return nil, err
	}

	bundle := map[string]any{
		"mediaType": "application/vnd.dev.sigstore.bundle+json;version=0.1",
		"verificationMaterial": map[string]any{
			"x509CertificateChain": map[string]any{"certificates": []any{map[string]any{"rawBytes": b64(leaf.Raw)}}},
			"tlogEntries": []any{map[string]any{
				"logIndex":          "0",
				"logId":             map[string]any{"keyId": b64(rekorID)},
				"kindVersion":       map[string]any{"kind": "dsse", "version": "0.0.1"},
				"integratedTime":    fmt.Sprint(integrated),
				"inclusionPromise":  map[string]any{"signedEntryTimestamp": b64(set)},
				"canonicalizedBody": b64(body),
			}},
		},
		"dsseEnvelope": envelope,
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(bundle); err != nil {
		return nil, err
	}
	return bytes.TrimSpace(out.Bytes()), nil
}
