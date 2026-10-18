package fixture

import (
	"archive/tar"
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"hash/crc32"
	"math/big"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/sigstoretest"
)

// OCITag is the one tag every fixture image has.
const OCITag = "1.0.0"

// OCIImage is a deterministic image served by the OCI fixture, a registry that
// speaks the distribution spec.
type OCIImage struct {
	Repo string
	// Size adds a deterministic payload of that many bytes to the layer.
	Size int
	// BadBlob serves the layer with other bytes than its digest names.
	BadBlob bool
	// BadSignature publishes a cosign signature for the image whose
	// certificate does not come from Sigstore.
	BadSignature bool
	// Signed publishes a cosign signature for the image made by the suite's
	// own Sigstore (sigstoretest), which verifies against the trust root an
	// organization is given for it and against no other.
	Signed bool
	// KeySigned publishes a cosign signature made with a key pair, the one
	// whose public key CosignPublicKey is: no certificate, and a signature a
	// mirror verifies once it is given that key.
	KeySigned bool
	// WrongKey publishes a cosign signature made with a key pair a mirror is
	// never given, so no registered key verifies it.
	WrongKey bool
	// BundleSigned publishes a signature in cosign's bundle format, attached as
	// an OCI referrer: made keylessly by the suite's own Sigstore, which verifies
	// against the trust root an organization is given for it and against no
	// other.
	BundleSigned bool
	// KeyBundleSigned publishes a bundle made with the suite's cosign key, which
	// a mirror verifies once it is given that key.
	KeyBundleSigned bool
	// WrongKeyBundle publishes a bundle made with a key no mirror is given.
	WrongKeyBundle bool
	// NotationSigned publishes a Notation signature attached as an OCI referrer,
	// made by the signer whose CA is NotationCACertificate, which a mirror trusts
	// once it is given that certificate.
	NotationSigned bool
	// NotationOther publishes a Notation signature by a signer whose CA no mirror
	// is given.
	NotationOther bool
	// Chart serves a Helm chart: the layer is the chart archive, named by the
	// last element of Repo, under Helm's media types.
	Chart bool
	// Prov gives a chart a provenance layer, the .prov file `helm push` uploads
	// beside a chart packaged with --sign, signed by the key a registry is given.
	Prov HelmSignature
}

// OCIMarker is the content of marker.txt in an image's layer; tests read it
// back from the pulled image to prove the right bytes were fetched.
func OCIMarker(repo string) string { return "conformance:" + repo + ":" + OCITag }

// OCIDefaultImages is the standard image set the Docker scenarios use. An
// image under a namespace ending in "-t<tag>" is an independent copy.
func OCIDefaultImages() []OCIImage {
	var lookalikes []OCIImage
	for _, repo := range OCILookalikes() {
		lookalikes = append(lookalikes, OCIImage{Repo: repo})
	}
	images := append(lookalikes, []OCIImage{
		{Repo: "conf/simple"},
		{Repo: "conf/other"},
		{Repo: "conf-b/large", Size: 3 << 20},
		{Repo: "conf/invalid-integrity", BadBlob: true},
		{Repo: "conf/badsig", BadSignature: true},
		{Repo: "conf/signed", Signed: true},
		{Repo: "conf/keysigned", KeySigned: true},
		{Repo: "conf/wrongkey", WrongKey: true},
		{Repo: "conf/bundlesigned", BundleSigned: true},
		{Repo: "conf/keybundle", KeyBundleSigned: true},
		{Repo: "conf/wrongkeybundle", WrongKeyBundle: true},
		{Repo: "conf/notation", NotationSigned: true},
		{Repo: "conf/notationother", NotationOther: true},
	}...)
	return append(images, ociDefaultCharts()...)
}

// ociDefaultCharts are Helm charts kept as OCI artifacts, for the Helm
// scenarios that run against an OCI registry. The chart is named by the last
// element of its repository.
func ociDefaultCharts() []OCIImage {
	var out []OCIImage
	for _, name := range OCIChartLookalikes() {
		out = append(out, OCIImage{Repo: name, Chart: true})
	}
	return append(out, []OCIImage{
		{Repo: "conf/hsimple", Chart: true},
		{Repo: "conf/hother", Chart: true},
		{Repo: "conf-b/hlarge", Chart: true, Size: 3 << 20},
		{Repo: "conf/hinvalid-integrity", Chart: true, BadBlob: true},
		{Repo: "conf/hbadsig", Chart: true, BadSignature: true},
		{Repo: "conf/hsigned", Chart: true, Signed: true},
		{Repo: "conf/hprov", Chart: true, Prov: HelmSigned},
		{Repo: "conf/hbadprov", Chart: true, Prov: HelmBadSignature},
	}...)
}

// OCIChartLookalikes are untagged chart names close to well-known charts, for
// the typosquat-detection scenarios.
func OCIChartLookalikes() []string {
	return []string{"ingress-nginxx", "ingress-nginxxx", "ingress-nginx-ui"}
}

// OCILookalikes are untagged repository names close to well-known images, for
// the typosquat-detection scenarios.
func OCILookalikes() []string { return []string{"postgress", "postgresss", "postgres-ui"} }

// OCIBuilt is an image's content.
type OCIBuilt struct {
	Image         OCIImage
	Config, Layer []byte
	// Prov is a chart's provenance file, when it has one.
	Prov           []byte
	ProvDigest     string
	Manifest       []byte
	ConfigDigest   string
	LayerDigest    string
	ManifestDigest string
	// Signature is the cosign signature image, when the image has one.
	Signature        []byte
	SignatureTag     string
	SignaturePayload []byte
	PayloadDigest    string
	// Bundle is the signature in cosign's bundle format, attached as a referrer
	// whose manifest is BundleManifest, when the image has one.
	Bundle               []byte
	BundleDigest         string
	BundleManifest       []byte
	BundleManifestDigest string
	// Notation is the Notation signature envelope, attached as a referrer whose
	// manifest is NotationManifest, when the image has one.
	Notation               []byte
	NotationDigest         string
	NotationManifest       []byte
	NotationManifestDigest string
}

func ociDigest(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// OCIBuild builds an image.
func OCIBuild(img OCIImage) OCIBuilt { return OCIBuildMarked(img, OCIMarker(img.Repo)) }

// OCIBuildMarked builds an image whose layer holds marker.
func OCIBuildMarked(img OCIImage, marker string) OCIBuilt {
	var raw bytes.Buffer
	tw := tar.NewWriter(&raw)
	add := func(name, content string) {
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content)), ModTime: time.Unix(1577836800, 0)})
		_, _ = tw.Write([]byte(content))
	}
	configType, layerType := "application/vnd.oci.image.config.v1+json", "application/vnd.oci.image.layer.v1.tar+gzip"
	var cfg map[string]any
	if img.Chart {
		name := path.Base(img.Repo)
		add(name+"/Chart.yaml", fmt.Sprintf("apiVersion: v2\nname: %s\nversion: %s\ndescription: %s\ntype: application\n", name, OCITag, marker))
		add(name+"/values.yaml", "replicas: 1\n")
		if img.Size > 0 {
			add(name+"/files/payload.dat", payload(img.Repo, img.Size))
		}
		configType, layerType = "application/vnd.cncf.helm.config.v1+json", "application/vnd.cncf.helm.chart.content.v1.tar+gzip"
		cfg = map[string]any{"apiVersion": "v2", "name": name, "version": OCITag, "description": marker, "type": "application"}
	} else {
		add("marker.txt", marker)
		if img.Size > 0 {
			add("payload.dat", payload(img.Repo, img.Size))
		}
	}
	_ = tw.Close()

	b := OCIBuilt{Image: img, Layer: gzipStored(raw.Bytes())}
	b.LayerDigest = ociDigest(b.Layer)
	if cfg == nil {
		cfg = map[string]any{
			"architecture": "amd64", "os": "linux", "config": map[string]any{},
			"rootfs": map[string]any{"type": "layers", "diff_ids": []string{ociDigest(raw.Bytes())}},
		}
	}
	b.Config, _ = json.Marshal(cfg)
	b.ConfigDigest = ociDigest(b.Config)
	var extra []any
	if img.Chart && img.Prov != HelmUnsigned {
		name := path.Base(img.Repo)
		b.Prov = provenanceFile(name, OCITag, marker, b.Layer, img.Prov == HelmBadSignature)
		b.ProvDigest = ociDigest(b.Prov)
		extra = append(extra, map[string]any{"mediaType": "application/vnd.cncf.helm.chart.provenance.v1.prov", "digest": b.ProvDigest, "size": len(b.Prov)})
	}
	b.Manifest = ociManifest(configType, layerType, b.ConfigDigest, len(b.Config), b.LayerDigest, len(b.Layer), extra...)
	b.ManifestDigest = ociDigest(b.Manifest)
	if img.BadSignature || img.Signed || img.KeySigned || img.WrongKey {
		b.buildSignature()
	}
	if img.BundleSigned || img.KeyBundleSigned || img.WrongKeyBundle {
		b.buildBundle()
	}
	if img.NotationSigned || img.NotationOther {
		b.buildNotation()
	}
	return b
}

// gzipStored wraps data in a gzip stream of stored blocks. The test and the
// fixture are built by different Go releases, whose compressors give
// different bytes and so different digests; this container is the same
// bytes for both.
func gzipStored(data []byte) []byte {
	var out bytes.Buffer
	out.Write([]byte{0x1f, 0x8b, 8, 0, 0, 0, 0, 0, 0, 0xff})
	for off := 0; ; {
		n := min(len(data)-off, 0xffff)
		final := byte(0)
		if off+n == len(data) {
			final = 1
		}
		out.WriteByte(final)
		out.Write([]byte{byte(n), byte(n >> 8), ^byte(n), ^byte(n >> 8)})
		out.Write(data[off : off+n])
		off += n
		if final == 1 {
			break
		}
	}
	var trailer [8]byte
	binary.LittleEndian.PutUint32(trailer[:4], crc32.ChecksumIEEE(data))
	binary.LittleEndian.PutUint32(trailer[4:], uint32(len(data)))
	out.Write(trailer[:])
	return out.Bytes()
}

// ociManifest is a manifest of one layer, and the extra layers after it.
func ociManifest(configType, layerType, configDigest string, configSize int, layerDigest string, layerSize int, extra ...any) []byte {
	m := map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.oci.image.manifest.v1+json",
		"config":        map[string]any{"mediaType": configType, "digest": configDigest, "size": configSize},
		"layers":        append([]any{map[string]any{"mediaType": layerType, "digest": layerDigest, "size": layerSize}}, extra...),
	}
	out, _ := json.Marshal(m)
	return out
}

// buildSignature gives the image a cosign signature in the form cosign
// publishes it, with a certificate no Sigstore root vouches for.
func (b *OCIBuilt) buildSignature() {
	payload, _ := json.Marshal(map[string]any{
		"critical": map[string]any{
			"identity": map[string]string{"docker-reference": b.Image.Repo},
			"image":    map[string]string{"docker-manifest-digest": b.ManifestDigest},
			"type":     "cosign container image signature",
		},
		"optional": nil,
	})
	b.SignaturePayload = payload
	b.PayloadDigest = ociDigest(payload)
	b.SignatureTag = strings.Replace(b.ManifestDigest, ":", "-", 1) + ".sig"
	annotations := map[string]string{}
	switch {
	case b.Image.KeySigned || b.Image.WrongKey:
		// A signature made with a key pair carries no certificate.
		good, other := cosignKeys()
		key := good
		if b.Image.WrongKey {
			key = other
		}
		annotations = map[string]string{
			"dev.cosignproject.cosign/signature": base64.StdEncoding.EncodeToString(cosignSign(key, payload)),
		}
	case b.Image.Signed:
		trusted, _, err := sigstoretest.Shared()
		if err != nil {
			panic(err)
		}
		cs, err := trusted.CosignSignature(sigstoretest.DefaultIdentity, payload)
		if err != nil {
			panic(err)
		}
		annotations = map[string]string{
			"dev.cosignproject.cosign/signature": cs.Signature,
			"dev.sigstore.cosign/certificate":    cs.Certificate,
			"dev.sigstore.cosign/bundle":         cs.Bundle,
		}
	default:
		sig := make([]byte, 64)
		_, _ = rand.Read(sig)
		annotations = map[string]string{
			"dev.cosignproject.cosign/signature": base64.StdEncoding.EncodeToString(sig),
			"dev.sigstore.cosign/certificate":    selfSignedPEM(),
		}
	}
	empty := []byte("{}")
	m := map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.oci.image.manifest.v1+json",
		"config":        map[string]any{"mediaType": "application/vnd.oci.image.config.v1+json", "digest": ociDigest(empty), "size": len(empty)},
		"layers": []any{map[string]any{
			"mediaType": "application/vnd.dev.cosign.simplesigning.v1+json", "digest": b.PayloadDigest, "size": len(payload),
			"annotations": annotations,
		}},
	}
	b.Signature, _ = json.Marshal(m)
}

// buildBundle gives the image a signature in cosign's bundle format, as
// `cosign sign --new-bundle-format` publishes it: an in-toto statement about the
// image's digest with an empty predicate of cosign's signature type, in a DSSE
// envelope, attached as a referrer whose artifact type is the bundle's media
// type. A keyless one is made by the suite's own Sigstore, the others with a
// cosign key.
func (b *OCIBuilt) buildBundle() {
	const bundleType = "application/vnd.dev.sigstore.bundle.v0.3+json"
	statement := []byte(`{"_type":"https://in-toto.io/Statement/v1","subject":[{"digest":{"sha256":"` +
		strings.TrimPrefix(b.ManifestDigest, "sha256:") + `"}}],"predicateType":"https://sigstore.dev/cosign/sign/v1","predicate":{}}`)
	var err error
	switch {
	case b.Image.BundleSigned:
		var trusted *sigstoretest.Authority
		if trusted, _, err = sigstoretest.Shared(); err == nil {
			b.Bundle, err = trusted.Bundle(sigstoretest.DefaultIdentity, statement)
		}
	default:
		good, other := cosignKeys()
		key := good
		if b.Image.WrongKeyBundle {
			key = other
		}
		b.Bundle = cosignKeyBundle(key, statement)
	}
	if err != nil {
		panic(err)
	}
	b.BundleDigest = ociDigest(b.Bundle)
	empty := []byte("{}")
	b.BundleManifest, _ = json.Marshal(map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.oci.image.manifest.v1+json",
		"artifactType":  bundleType,
		"config":        map[string]any{"mediaType": "application/vnd.oci.empty.v1+json", "digest": ociDigest(empty), "size": len(empty)},
		"layers":        []any{map[string]any{"mediaType": bundleType, "digest": b.BundleDigest, "size": len(b.Bundle)}},
		"subject":       map[string]any{"mediaType": "application/vnd.oci.image.manifest.v1+json", "digest": b.ManifestDigest, "size": len(b.Manifest)},
	})
	b.BundleManifestDigest = ociDigest(b.BundleManifest)
}

// buildNotation gives the image a Notation signature as `notation sign`
// publishes it: a JWS envelope over a payload naming the image's manifest,
// attached as a referrer whose artifact type is Notation's.
func (b *OCIBuilt) buildNotation() {
	const (
		sigType  = "application/vnd.cncf.notary.signature"
		jwsType  = "application/jose+json"
		manifest = "application/vnd.oci.image.manifest.v1+json"
	)
	b.Notation = notationEnvelope(b.Image.NotationSigned, b.ManifestDigest, len(b.Manifest))
	b.NotationDigest = ociDigest(b.Notation)
	empty := []byte("{}")
	b.NotationManifest, _ = json.Marshal(map[string]any{
		"schemaVersion": 2,
		"mediaType":     manifest,
		"artifactType":  sigType,
		"config":        map[string]any{"mediaType": "application/vnd.oci.empty.v1+json", "digest": ociDigest(empty), "size": len(empty)},
		"layers":        []any{map[string]any{"mediaType": jwsType, "digest": b.NotationDigest, "size": len(b.Notation)}},
		"subject":       map[string]any{"mediaType": manifest, "digest": b.ManifestDigest, "size": len(b.Manifest)},
	})
	b.NotationManifestDigest = ociDigest(b.NotationManifest)
}

// selfSignedPEM is a certificate that is not from Fulcio.
func selfSignedPEM() string {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "not-fulcio"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning},
	}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

// OCIBuiltFor is the image the default set serves under repo, a template's
// name or a scenario's copy of it.
func OCIBuiltFor(repo string) (OCIBuilt, bool) {
	for _, tmpl := range OCIDefaultImages() {
		if tmpl.Repo == repo {
			return OCIBuild(tmpl), true
		}
		if ns, rest, cut := strings.Cut(repo, "/"); cut {
			if m := tagSuffix.FindStringSubmatch(ns); m != nil && tmpl.Repo == m[1]+"/"+rest {
				tmpl.Repo = repo
				return OCIBuild(tmpl), true
			}
		}
	}
	return OCIBuilt{}, false
}

// OCI returns a handler speaking the OCI distribution spec for templates.
func OCI(templates []OCIImage) http.Handler {
	byRepo := map[string]OCIImage{}
	for _, t := range templates {
		byRepo[t.Repo] = t
	}
	return &ociHandler{templates: byRepo, built: map[string]*OCIBuilt{}}
}

type ociHandler struct {
	templates map[string]OCIImage

	mu    sync.Mutex
	built map[string]*OCIBuilt
}

func (h *ociHandler) lookup(repo string) (*OCIBuilt, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if b, ok := h.built[repo]; ok {
		return b, true
	}
	tmpl, ok := h.templates[repo]
	if !ok {
		if ns, rest, cut := strings.Cut(repo, "/"); cut {
			if m := tagSuffix.FindStringSubmatch(ns); m != nil {
				tmpl, ok = h.templates[m[1]+"/"+rest]
			}
		}
	}
	if !ok {
		return nil, false
	}
	tmpl.Repo = repo
	b := OCIBuild(tmpl)
	h.built[repo] = &b
	return &b, true
}

func (h *ociHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		ociError(w, http.StatusMethodNotAllowed, "UNSUPPORTED", "method not allowed")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/v2/")
	if r.URL.Path == "/v2/" || r.URL.Path == "/v2" {
		w.Header().Set("Docker-Distribution-API-Version", "registry/2.0")
		_, _ = w.Write([]byte("{}"))
		return
	}
	switch {
	case strings.Contains(path, "/manifests/"):
		repo, ref, _ := strings.Cut(path, "/manifests/")
		h.manifest(w, r, repo, ref)
	case strings.Contains(path, "/blobs/"):
		repo, digest, _ := strings.Cut(path, "/blobs/")
		h.blob(w, r, repo, digest)
	case strings.Contains(path, "/referrers/"):
		repo, digest, _ := strings.Cut(path, "/referrers/")
		h.referrers(w, r, repo, digest)
	case strings.HasSuffix(path, "/tags/list"):
		repo := strings.TrimSuffix(path, "/tags/list")
		b, ok := h.lookup(repo)
		if !ok {
			ociError(w, http.StatusNotFound, "NAME_UNKNOWN", "repository name not known to registry")
			return
		}
		tags := []string{OCITag}
		if b.Signature != nil {
			tags = append(tags, b.SignatureTag)
		}
		writeJSONWithETag(w, r, map[string]any{"name": repo, "tags": tags})
	default:
		ociError(w, http.StatusNotFound, "NAME_UNKNOWN", "not found")
	}
}

func (h *ociHandler) manifest(w http.ResponseWriter, r *http.Request, repo, ref string) {
	b, ok := h.lookup(repo)
	if !ok {
		ociError(w, http.StatusNotFound, "NAME_UNKNOWN", "repository name not known to registry")
		return
	}
	var body []byte
	switch {
	case ref == OCITag || ref == "latest" || ref == b.ManifestDigest:
		body = b.Manifest
	case b.Signature != nil && (ref == b.SignatureTag || ref == ociDigest(b.Signature)):
		body = b.Signature
	case b.BundleManifest != nil && ref == b.BundleManifestDigest:
		body = b.BundleManifest
	case b.NotationManifest != nil && ref == b.NotationManifestDigest:
		body = b.NotationManifest
	default:
		ociError(w, http.StatusNotFound, "MANIFEST_UNKNOWN", "manifest unknown")
		return
	}
	w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
	w.Header().Set("Docker-Content-Digest", ociDigest(body))
	etag := `"` + ociDigest(body) + `"`
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Length", fmt.Sprint(len(body)))
	_, _ = w.Write(body)
}

// referrers answers the referrers API: what refers to the image with digest,
// of the artifact type asked for when one is. A signature bundle and a Notation
// signature do, for an image that has one; every other answer is an empty list,
// as a registry that has the API gives.
func (h *ociHandler) referrers(w http.ResponseWriter, r *http.Request, repo, digest string) {
	b, ok := h.lookup(repo)
	if !ok {
		ociError(w, http.StatusNotFound, "NAME_UNKNOWN", "repository name not known to registry")
		return
	}
	manifests := []any{}
	add := func(manifest []byte, manifestDigest, artifactType string) {
		if manifest == nil || digest != b.ManifestDigest || (r.URL.Query().Get("artifactType") != "" && r.URL.Query().Get("artifactType") != artifactType) {
			return
		}
		manifests = append(manifests, map[string]any{
			"mediaType":    "application/vnd.oci.image.manifest.v1+json",
			"digest":       manifestDigest,
			"size":         len(manifest),
			"artifactType": artifactType,
		})
	}
	add(b.BundleManifest, b.BundleManifestDigest, "application/vnd.dev.sigstore.bundle.v0.3+json")
	add(b.NotationManifest, b.NotationManifestDigest, "application/vnd.cncf.notary.signature")
	body, _ := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.oci.image.index.v1+json",
		"manifests":     manifests,
	})
	w.Header().Set("Content-Type", "application/vnd.oci.image.index.v1+json")
	w.Header().Set("Content-Length", fmt.Sprint(len(body)))
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

func (h *ociHandler) blob(w http.ResponseWriter, r *http.Request, repo, digest string) {
	b, ok := h.lookup(repo)
	if !ok {
		ociError(w, http.StatusNotFound, "NAME_UNKNOWN", "repository name not known to registry")
		return
	}
	var body []byte
	switch digest {
	case b.ConfigDigest:
		body = b.Config
	case b.LayerDigest:
		body = b.Layer
		if b.Image.BadBlob {
			body = append([]byte(nil), body...)
			body[len(body)-1] ^= 0xff
		}
	case b.PayloadDigest:
		body = b.SignaturePayload
	case b.ProvDigest:
		body = b.Prov
	case b.BundleDigest:
		body = b.Bundle
	case b.NotationDigest:
		body = b.Notation
	case ociDigest([]byte("{}")):
		body = []byte("{}")
	default:
		ociError(w, http.StatusNotFound, "BLOB_UNKNOWN", "blob unknown to registry")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Docker-Content-Digest", digest)
	w.Header().Set("Content-Length", fmt.Sprint(len(body)))
	_, _ = w.Write(body)
}

func ociError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"errors": []map[string]string{{"code": code, "message": msg}}})
}
