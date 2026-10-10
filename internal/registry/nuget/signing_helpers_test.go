package nuget

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"hash/crc32"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Builders for correctly signed synthetic packages, so each way a signature can
// be wrong can be produced on its own. DER is assembled by hand rather than
// through the code under test.

func der(tag int, class int, compound bool, content ...[]byte) []byte {
	b, err := asn1.Marshal(asn1.RawValue{Class: class, Tag: tag, IsCompound: compound, Bytes: bytes.Join(content, nil)})
	if err != nil {
		panic(err)
	}
	return b
}

func seq(parts ...[]byte) []byte { return der(asn1.TagSequence, asn1.ClassUniversal, true, parts...) }
func set(parts ...[]byte) []byte { return der(asn1.TagSet, asn1.ClassUniversal, true, parts...) }
func ctx(tag int, parts ...[]byte) []byte {
	return der(tag, asn1.ClassContextSpecific, true, parts...)
}
func mustMarshal(v any, params ...string) []byte {
	var b []byte
	var err error
	if len(params) > 0 {
		b, err = asn1.MarshalWithParams(v, params[0])
	} else {
		b, err = asn1.Marshal(v)
	}
	if err != nil {
		panic(err)
	}
	return b
}
func oid(o asn1.ObjectIdentifier) []byte { return mustMarshal(o) }
func octets(b []byte) []byte             { return mustMarshal(b) }
func integer(n int64) []byte             { return mustMarshal(n) }
func nullDER() []byte                    { return mustMarshal(asn1.NullRawValue) }

var (
	testDataOID   = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 1}
	testTSTInfoID = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 16, 1, 4}
	testContentTy = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 3}
)

func sha256Alg() []byte { return seq(oid(oidSHA256), nullDER()) }

func attr(t asn1.ObjectIdentifier, values ...[]byte) []byte { return seq(oid(t), set(values...)) }

// testCert is a key and its certificate.
type testCert struct {
	key  *rsa.PrivateKey
	cert *x509.Certificate
}

func newTestCert(t *testing.T, cn string, from, to time.Time, parent *testCert, ca bool, eku ...x509.ExtKeyUsage) *testCert {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	serial, _ := rand.Int(rand.Reader, big.NewInt(1<<62))
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             from,
		NotAfter:              to,
		ExtKeyUsage:           eku,
		BasicConstraintsValid: true,
		IsCA:                  ca,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
	}
	signer, issuer := key, tmpl
	if parent != nil {
		signer, issuer = parent.key, parent.cert
	}
	raw, err := x509.CreateCertificate(rand.Reader, tmpl, issuer, &key.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(raw)
	if err != nil {
		t.Fatal(err)
	}
	return &testCert{key: key, cert: cert}
}

func (c *testCert) fingerprint() string {
	sum := sha256.Sum256(c.cert.Raw)
	return hexString(sum[:])
}

func hexString(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, 0, len(b)*2)
	for _, x := range b {
		out = append(out, digits[x>>4], digits[x&0xf])
	}
	return string(out)
}

func issuerAndSerial(c *x509.Certificate) []byte {
	return seq(c.RawIssuer, mustMarshal(c.SerialNumber))
}

// signerInfo builds a SignerInfo by cert over content. commit is the commitment
// type it states; unsigned is the content of its unsigned attributes, if any.
func signerInfo(t *testing.T, c *testCert, content []byte, commit asn1.ObjectIdentifier, unsigned ...[]byte) (info []byte, signature []byte) {
	t.Helper()
	sum := sha256.Sum256(content)
	attrs := [][]byte{
		attr(testContentTy, oid(testDataOID)),
		attr(oidMessageDigest, octets(sum[:])),
	}
	if commit != nil {
		attrs = append(attrs, attr(oidCommitment, seq(oid(commit))))
	}
	return signerInfoWithAttrs(t, c, attrs, unsigned...)
}

func signerInfoWithAttrs(t *testing.T, c *testCert, attrs [][]byte, unsigned ...[]byte) (info []byte, signature []byte) {
	t.Helper()
	toSign := set(attrs...)
	digest := sha256.Sum256(toSign)
	sig, err := rsa.SignPKCS1v15(rand.Reader, c.key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	parts := [][]byte{
		integer(1), issuerAndSerial(c.cert), sha256Alg(),
		ctx(0, attrs...),
		seq(oid(oidSHA256WithRSA), nullDER()),
		octets(sig),
	}
	if len(unsigned) > 0 {
		parts = append(parts, ctx(1, unsigned...))
	}
	return seq(parts...), sig
}

func signedDataDER(eType asn1.ObjectIdentifier, content []byte, certs []*x509.Certificate, signers ...[]byte) []byte {
	var rawCerts [][]byte
	for _, c := range certs {
		rawCerts = append(rawCerts, c.Raw)
	}
	body := seq(
		integer(1),
		set(sha256Alg()),
		seq(oid(eType), ctx(0, octets(content))),
		ctx(0, rawCerts...),
		set(signers...),
	)
	return seq(oid(oidSignedData), ctx(0, body))
}

// testTSA is a timestamp authority with its own root.
type testTSA struct {
	root *testCert
	leaf *testCert
}

func newTestTSA(t *testing.T, from, to time.Time) *testTSA {
	t.Helper()
	root := newTestCert(t, "Test TSA Root", from.Add(-24*time.Hour), to.Add(24*time.Hour), nil, true)
	leaf := newTestCert(t, "Test TSA", from, to, root, false, x509.ExtKeyUsageTimeStamping)
	return &testTSA{root: root, leaf: leaf}
}

func (a *testTSA) pool() *x509.CertPool {
	p := x509.NewCertPool()
	p.AddCert(a.root.cert)
	return p
}

// token returns an RFC 3161 token stating that signature existed at at.
func (a *testTSA) token(t *testing.T, signature []byte, at time.Time) []byte {
	t.Helper()
	sum := sha256.Sum256(signature)
	info := seq(
		integer(1), oid(asn1.ObjectIdentifier{1, 2, 3, 4}),
		seq(sha256Alg(), octets(sum[:])),
		integer(7),
		mustMarshal(at.UTC(), "generalized"),
	)
	si, _ := signerInfo(t, a.leaf, info, nil)
	return signedDataDER(testTSTInfoID, info, []*x509.Certificate{a.leaf.cert}, si)
}

// packageSpec describes a synthetic signed package.
type packageSpec struct {
	// repo signs as the repository.
	repo *testCert
	// author, when set, signs first and repo countersigns.
	author *testCert
	// tsa, when set, timestamps the repository's signature at stamp.
	tsa   *testTSA
	stamp time.Time
	// hashed overrides the hash the signature states; empty is the real one.
	hashed string
	// stampOver, when set, is what the timestamp claims to cover instead of the
	// signature it is attached to.
	stampOver []byte
	// files are the package's contents.
	files map[string]string
}

// addEntry writes an entry with its sizes and CRC in the local header, as a
// signed NuGet package does, rather than after the data in a descriptor.
func addEntry(t *testing.T, w *zip.Writer, name string, method uint16, data []byte) {
	t.Helper()
	stored := data
	if method == zip.Deflate {
		var buf bytes.Buffer
		fw, err := flate.NewWriter(&buf, flate.BestCompression)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fw.Write(data)
		_ = fw.Close()
		stored = buf.Bytes()
	}
	cw, err := w.CreateRaw(&zip.FileHeader{
		Name: name, Method: method, CRC32: crc32.ChecksumIEEE(data),
		CompressedSize64: uint64(len(stored)), UncompressedSize64: uint64(len(data)),
		Modified: time.Date(2024, 1, 2, 3, 4, 6, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = cw.Write(stored)
}

func writeEntries(t *testing.T, w *zip.Writer, files map[string]string) {
	t.Helper()
	for _, name := range []string{"a.nuspec", "lib/net8.0/a.dll"} {
		addEntry(t, w, name, zip.Deflate, []byte(files[name]))
	}
}

// buildSignedPackage writes a package signed per spec and returns its path.
func buildSignedPackage(t *testing.T, spec packageSpec) string {
	t.Helper()
	if spec.files == nil {
		spec.files = map[string]string{"a.nuspec": "<package/>", "lib/net8.0/a.dll": "MZ-binary"}
	}

	// The package as it was before signing, and its hash.
	var unsigned bytes.Buffer
	uw := zip.NewWriter(&unsigned)
	writeEntries(t, uw, spec.files)
	if err := uw.Close(); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(unsigned.Bytes())
	stated := base64.StdEncoding.EncodeToString(sum[:])
	if spec.hashed != "" {
		stated = spec.hashed
	}
	content := []byte("Version:1\n\n2.16.840.1.101.3.4.2.1-Hash:" + stated + "\n\n")

	// timestamped builds a signer of content with the timestamp, if any, attached.
	// RSA PKCS#1 v1.5 is deterministic, so signing once to learn the signature
	// value the timestamp covers, and again with it attached, gives the same value.
	timestamped := func(c *testCert, content []byte, commit asn1.ObjectIdentifier, extra ...[]byte) []byte {
		unsigned := extra
		if spec.tsa != nil {
			_, sig := signerInfo(t, c, content, commit)
			if spec.stampOver != nil {
				sig = spec.stampOver
			}
			unsigned = append(unsigned, attr(oidTimestampToken, spec.tsa.token(t, sig, spec.stamp)))
		}
		info, _ := signerInfo(t, c, content, commit, unsigned...)
		return info
	}

	var outer []byte
	switch {
	case spec.author == nil:
		repo := timestamped(spec.repo, content, oidProofOfReceipt)
		outer = signedDataDER(testDataOID, content, []*x509.Certificate{spec.repo.cert}, repo)
	case spec.repo == nil:
		// Signed by its author and countersigned by no one.
		author, _ := signerInfo(t, spec.author, content, oidProofOfOrigin)
		outer = signedDataDER(testDataOID, content, []*x509.Certificate{spec.author.cert}, author)
	default:
		// The author signs the content; the repository countersigns the author's
		// signature value, and its timestamp covers the countersignature.
		_, authorSig := signerInfo(t, spec.author, content, oidProofOfOrigin)
		counter := timestamped(spec.repo, authorSig, oidProofOfReceipt)
		author, _ := signerInfo(t, spec.author, content, oidProofOfOrigin, attr(oidCounterSig, counter))
		outer = signedDataDER(testDataOID, content, []*x509.Certificate{spec.author.cert, spec.repo.cert}, author)
	}

	// The signed package: the same entries, then the signature as the last entry.
	path := filepath.Join(t.TempDir(), "signed.nupkg")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	writeEntries(t, w, spec.files)
	addEntry(t, w, signatureEntry, zip.Store, outer)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	return path
}
