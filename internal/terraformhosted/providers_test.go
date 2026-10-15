package terraformhosted_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
)

// signer is an OpenPGP key a test registers on a registry and signs with.
type signer struct {
	entity *openpgp.Entity
	armor  string
}

var (
	signersMu sync.Mutex
	signers   = map[string]signer{}
)

// newSigner returns the named test key, generated once: RSA keys are slow to
// make.
func newSigner(t *testing.T, name string) signer {
	t.Helper()
	signersMu.Lock()
	defer signersMu.Unlock()
	if s, ok := signers[name]; ok {
		return s
	}
	entity, err := openpgp.NewEntity(name, "", name+"@example.test", nil)
	if err != nil {
		t.Fatalf("NewEntity: %v", err)
	}
	var buf bytes.Buffer
	w, err := armor.Encode(&buf, openpgp.PublicKeyType, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := entity.Serialize(w); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	s := signer{entity: entity, armor: buf.String()}
	signers[name] = s
	return s
}

// signBinary makes the binary detached signature `gpg --detach-sign` writes,
// the form Terraform and OpenTofu need.
func (s signer) signBinary(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := openpgp.DetachSign(&buf, s.entity, bytes.NewReader(data), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func (s signer) signArmored(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := openpgp.ArmoredDetachSign(&buf, s.entity, bytes.NewReader(data), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// release is a provider version as goreleaser makes one: a zip per platform, a
// SHA256SUMS file and its signature.
type release struct {
	typ, version string
	zips         []file
	shasums      []byte
	sig          []byte
}

// zipName is the file name of a platform zip.
func zipName(typ, version, platform string) string {
	return "terraform-provider-" + typ + "_" + version + "_" + platform + ".zip"
}

// newRelease builds a release for the platforms ("linux_amd64"), signed by s.
func newRelease(t *testing.T, s signer, typ, version string, platforms ...string) release {
	t.Helper()
	r := release{typ: typ, version: version}
	var sums strings.Builder
	for _, p := range platforms {
		name := zipName(typ, version, p)
		data := []byte("PK-fake-zip-of-" + name)
		r.zips = append(r.zips, file{"package", name, data})
		fmt.Fprintf(&sums, "%s  %s\n", sha256Hex(data), name)
	}
	r.shasums = []byte(sums.String())
	r.sig = s.signBinary(t, r.shasums)
	return r
}

func (r release) files() []file {
	files := append([]file(nil), r.zips...)
	return append(files, file{"shasums", "terraform-provider-" + r.typ + "_" + r.version + "_SHA256SUMS", r.shasums},
		file{"shasums_sig", "terraform-provider-" + r.typ + "_" + r.version + "_SHA256SUMS.sig", r.sig})
}

func (e *env) uploadProvider(t *testing.T, registryID, ns string, r release, protocols string) *httptest.ResponseRecorder {
	t.Helper()
	fields := [][2]string{{"namespace", ns}, {"type", r.typ}, {"version", r.version}}
	if protocols != "" {
		fields = append(fields, [2]string{"protocols", protocols})
	}
	return e.post(t, tokenOwner, e.providerUploadPath(registryID), fields, r.files())
}

func (e *env) mustUploadProvider(t *testing.T, ns string, r release, protocols string) {
	t.Helper()
	if rec := e.uploadProvider(t, e.hosted.ID, ns, r, protocols); rec.Code != http.StatusCreated {
		t.Fatalf("upload provider %s/%s@%s: %s", ns, r.typ, r.version, describe(rec))
	}
}

func providerVersionsPath(ns, typ string) string {
	return "/terraform/providers/v1/" + ns + "/" + typ + "/versions"
}

func providerDownloadPath(ns, typ, version, os, arch string) string {
	return "/terraform/providers/v1/" + ns + "/" + typ + "/" + version + "/download/" + os + "/" + arch
}

type downloadDoc struct {
	Protocols           []string `json:"protocols"`
	OS                  string   `json:"os"`
	Arch                string   `json:"arch"`
	Filename            string   `json:"filename"`
	DownloadURL         string   `json:"download_url"`
	ShasumsURL          string   `json:"shasums_url"`
	ShasumsSignatureURL string   `json:"shasums_signature_url"`
	Shasum              string   `json:"shasum"`
	SigningKeys         struct {
		GPGPublicKeys []struct {
			KeyID      string `json:"key_id"`
			ASCIIArmor string `json:"ascii_armor"`
		} `json:"gpg_public_keys"`
	} `json:"signing_keys"`
}

func providerDownload(t *testing.T, e *env, reg registries.Registry, ns, typ, version, os, arch string) downloadDoc {
	t.Helper()
	rec := e.get(reg, providerDownloadPath(ns, typ, version, os, arch), tokenOwner)
	requireStatus(t, rec, http.StatusOK)
	var doc downloadDoc
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

// The whole read path of a hosted provider: versions, the download metadata,
// and the zip, SHA256SUMS and signature behind its URLs, which verify the way
// the clients verify them.
func TestProvider_UploadAndInstallFlow(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		s := newSigner(t, "release")
		key := e.registerKey(t, e.hosted.ID, s)
		r := newRelease(t, s, "random", "1.2.3", "linux_amd64", "darwin_arm64")
		e.mustUploadProvider(t, nsAcme, r, "5.0,6.0")
		older := newRelease(t, s, "random", "1.10.0", "linux_amd64")
		e.mustUploadProvider(t, nsAcme, older, "")

		rec := e.get(e.hosted, providerVersionsPath(nsAcme, "random"), tokenOwner)
		requireStatus(t, rec, http.StatusOK)
		var versions struct {
			Versions []struct {
				Version   string   `json:"version"`
				Protocols []string `json:"protocols"`
				Platforms []struct {
					OS   string `json:"os"`
					Arch string `json:"arch"`
				} `json:"platforms"`
			} `json:"versions"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &versions); err != nil {
			t.Fatal(err)
		}
		if len(versions.Versions) != 2 || versions.Versions[0].Version != "1.2.3" || versions.Versions[1].Version != "1.10.0" {
			t.Fatalf("versions = %+v, want 1.2.3 then 1.10.0", versions.Versions)
		}
		if got := versions.Versions[0]; strings.Join(got.Protocols, ",") != "5.0,6.0" || len(got.Platforms) != 2 {
			t.Fatalf("1.2.3 = %+v, want protocols 5.0,6.0 and two platforms", got)
		}
		if got := versions.Versions[1].Protocols; len(got) != 1 || got[0] != "5.0" {
			t.Fatalf("1.10.0 protocols = %v, want the documented default 5.0", got)
		}

		doc := providerDownload(t, e, e.hosted, nsAcme, "random", "1.2.3", "darwin", "arm64")
		wantName := zipName("random", "1.2.3", "darwin_arm64")
		if doc.Filename != wantName || doc.OS != "darwin" || doc.Arch != "arm64" || doc.Shasum != sha256Hex(r.zips[1].data) {
			t.Fatalf("download doc = %+v", doc)
		}
		for name, u := range map[string]string{"download_url": doc.DownloadURL, "shasums_url": doc.ShasumsURL, "shasums_signature_url": doc.ShasumsSignatureURL} {
			parsed, err := url.Parse(u)
			if err != nil || parsed.IsAbs() || !strings.HasPrefix(u, "/terraform/providers/v1/archive/acme/random/1.2.3/") {
				t.Errorf("%s = %q, want a root-relative archive URL", name, u)
			}
		}
		if len(doc.SigningKeys.GPGPublicKeys) != 1 || doc.SigningKeys.GPGPublicKeys[0].ASCIIArmor != key.PublicKey || doc.SigningKeys.GPGPublicKeys[0].KeyID != key.KeyID {
			t.Fatalf("signing_keys = %+v, want the registered key", doc.SigningKeys)
		}

		zipRec := e.get(e.hosted, doc.DownloadURL, "")
		requireStatus(t, zipRec, http.StatusOK)
		if !bytes.Equal(zipRec.Body.Bytes(), r.zips[1].data) || zipRec.Header().Get("Content-Type") != "application/zip" {
			t.Fatal("the served zip is not the uploaded one")
		}
		sumsRec := e.get(e.hosted, doc.ShasumsURL, "")
		requireStatus(t, sumsRec, http.StatusOK)
		if !bytes.Equal(sumsRec.Body.Bytes(), r.shasums) {
			t.Fatal("SHA256SUMS is not served verbatim")
		}
		sigRec := e.get(e.hosted, doc.ShasumsSignatureURL, "")
		requireStatus(t, sigRec, http.StatusOK)
		if !bytes.Equal(sigRec.Body.Bytes(), r.sig) {
			t.Fatal("the signature is not served verbatim")
		}
		// What a client does: verify the signature with the key the download
		// metadata carries, then the zip against SHA256SUMS.
		ring, err := openpgp.ReadArmoredKeyRing(strings.NewReader(doc.SigningKeys.GPGPublicKeys[0].ASCIIArmor))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := openpgp.CheckDetachedSignature(ring, bytes.NewReader(sumsRec.Body.Bytes()), bytes.NewReader(sigRec.Body.Bytes()), nil); err != nil {
			t.Fatalf("the served signature does not verify against the served key: %v", err)
		}
		if !strings.Contains(sumsRec.Body.String(), sha256Hex(zipRec.Body.Bytes())+"  "+doc.Filename) {
			t.Fatal("the served zip is not the one SHA256SUMS lists")
		}
		head := e.request(e.hosted, http.MethodHead, doc.DownloadURL, "")
		requireStatus(t, head, http.StatusOK)
		if head.Body.Len() != 0 || head.Header().Get("Content-Length") == "" {
			t.Errorf("HEAD on the zip: body %d bytes, headers %v", head.Body.Len(), head.Header())
		}
	})
}

func TestProvider_UploadWarnsWhenProtocolsAreMissing(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		s := newSigner(t, "release")
		e.registerKey(t, e.hosted.ID, s)
		rec := e.uploadProvider(t, e.hosted.ID, nsAcme, newRelease(t, s, "random", "1.0.0", "linux_amd64"), "")
		requireStatus(t, rec, http.StatusCreated)
		var out struct {
			Warnings  []string `json:"warnings"`
			Platforms []any    `json:"platforms"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		if len(out.Warnings) != 1 || !strings.Contains(out.Warnings[0], "5.0") || len(out.Platforms) != 1 {
			t.Fatalf("response = %s, want a warning naming the assumed protocol", rec.Body.String())
		}
		rec = e.uploadProvider(t, e.hosted.ID, nsAcme, newRelease(t, s, "random", "1.0.1", "linux_amd64"), "6.0")
		requireStatus(t, rec, http.StatusCreated)
		out.Warnings = nil
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		if len(out.Warnings) != 0 {
			t.Fatalf("warnings = %v with protocols given, want none", out.Warnings)
		}
	})
}

func TestProvider_UploadValidation(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		s := newSigner(t, "release")
		stranger := newSigner(t, "stranger")
		e.registerKey(t, e.hosted.ID, s)
		good := newRelease(t, s, "random", "1.0.0", "linux_amd64", "darwin_arm64")

		type tc struct {
			name    string
			mutate  func(r *release)
			version string
		}
		cases := []tc{
			{"armored signature", func(r *release) { r.sig = s.signArmored(t, r.shasums) }, "1.0.0"},
			{"signed by an unregistered key", func(r *release) { r.sig = stranger.signBinary(t, r.shasums) }, "1.0.0"},
			{"signature of other content", func(r *release) { r.sig = s.signBinary(t, []byte("other")) }, "1.0.0"},
			{"signature is garbage", func(r *release) { r.sig = []byte("garbage") }, "1.0.0"},
			{"SHA256SUMS edited after signing", func(r *release) { r.shasums = append([]byte("\n"), r.shasums...); r.shasums = append(r.shasums, '\n') }, "1.0.0"},
			{"a zip that differs from SHA256SUMS", func(r *release) { r.zips[0].data = []byte("tampered") }, "1.0.0"},
			{"a zip missing from SHA256SUMS", func(r *release) {
				r.shasums = []byte(strings.Split(string(r.shasums), "\n")[0] + "\n")
				r.sig = s.signBinary(t, r.shasums)
			}, "1.0.0"},
			{"malformed SHA256SUMS", func(r *release) { r.shasums = []byte("not a checksum line\n"); r.sig = s.signBinary(t, r.shasums) }, "1.0.0"},
			{"a zip named for another version", func(r *release) { r.zips[0].name = zipName("random", "2.0.0", "linux_amd64") }, "1.0.0"},
			{"a zip named for another provider", func(r *release) { r.zips[0].name = zipName("other", "1.0.0", "linux_amd64") }, "1.0.0"},
			{"a zip without a platform", func(r *release) { r.zips[0].name = "terraform-provider-random_1.0.0.zip" }, "1.0.0"},
			{"two zips for one platform", func(r *release) { r.zips[1].name = r.zips[0].name }, "1.0.0"},
			{"no zips", func(r *release) { r.zips = nil }, "1.0.0"},
			{"not a semantic version", func(r *release) {}, "1.0"},
		}
		for _, c := range cases {
			r := good
			r.zips = append([]file(nil), good.zips...)
			c.mutate(&r)
			r.version = c.version
			rec := e.uploadProvider(t, e.hosted.ID, nsAcme, r, "5.0")
			if rec.Code != http.StatusBadRequest {
				t.Errorf("%s: status = %d, want 400 (body %s)", c.name, rec.Code, rec.Body.String())
			}
		}
		// Nothing was published by any of them.
		requireStatus(t, e.get(e.hosted, providerVersionsPath(nsAcme, "random"), tokenOwner), http.StatusNotFound)

		for name, protocols := range map[string]string{"words": "five", "three parts": "5.0.1", "empty parts only": ",,x"} {
			if rec := e.uploadProvider(t, e.hosted.ID, nsAcme, good, protocols); rec.Code != http.StatusBadRequest {
				t.Errorf("protocols %s: status = %d, want 400", name, rec.Code)
			}
		}
		// The release itself is fine.
		requireStatus(t, e.uploadProvider(t, e.hosted.ID, nsAcme, good, "5.0"), http.StatusCreated)
	})
}

func TestProvider_RegistryWithoutAKeyRefusesUploads(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		s := newSigner(t, "release")
		rec := e.uploadProvider(t, e.hosted.ID, nsAcme, newRelease(t, s, "random", "1.0.0", "linux_amd64"), "5.0")
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "signing key") {
			t.Fatalf("status = %d, body = %s, want 400 telling the admin to register a key", rec.Code, rec.Body.String())
		}
	})
}

func TestProvider_RevokedKeyCannotSignNewReleasesButKeepsServingOldOnes(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		s := newSigner(t, "release")
		key := e.registerKey(t, e.hosted.ID, s)
		e.mustUploadProvider(t, nsAcme, newRelease(t, s, "random", "1.0.0", "linux_amd64"), "5.0")
		if _, err := e.keys.Revoke(context.Background(), e.tenant, e.hosted.ID, key.ID); err != nil {
			t.Fatal(err)
		}
		if rec := e.uploadProvider(t, e.hosted.ID, nsAcme, newRelease(t, s, "random", "1.0.1", "linux_amd64"), "5.0"); rec.Code != http.StatusBadRequest {
			t.Errorf("upload signed by the revoked key: status = %d, want 400", rec.Code)
		}
		// The release it signed still installs: clients need that key to verify it.
		doc := providerDownload(t, e, e.hosted, nsAcme, "random", "1.0.0", "linux", "amd64")
		if len(doc.SigningKeys.GPGPublicKeys) != 1 || doc.SigningKeys.GPGPublicKeys[0].ASCIIArmor != key.PublicKey {
			t.Fatalf("signing_keys = %+v, want the revoked key still served for what it signed", doc.SigningKeys)
		}
	})
}

// A duplicate upload in any spelling of the version is refused and the first
// release keeps being served.
func TestProvider_DuplicateVersionKeepsTheOriginal(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		s := newSigner(t, "release")
		e.registerKey(t, e.hosted.ID, s)
		first := newRelease(t, s, "random", "1.0.0+first", "linux_amd64")
		e.mustUploadProvider(t, nsAcme, first, "5.0")
		for _, version := range []string{"1.0.0+first", "1.0.0+second", "v1.0.0", "1.0.0"} {
			other := newRelease(t, s, "random", strings.TrimPrefix(version, "v"), "linux_amd64")
			other.zips[0].data = []byte("different bytes " + version)
			other.shasums = []byte(sha256Hex(other.zips[0].data) + "  " + other.zips[0].name + "\n")
			other.sig = s.signBinary(t, other.shasums)
			if rec := e.uploadProvider(t, e.hosted.ID, nsAcme, other, "5.0"); rec.Code != http.StatusConflict {
				t.Errorf("upload of %s: status = %d, want 409 (body %s)", version, rec.Code, rec.Body.String())
			}
		}
		doc := providerDownload(t, e, e.hosted, nsAcme, "random", "1.0.0", "linux", "amd64")
		rec := e.get(e.hosted, doc.DownloadURL, "")
		requireStatus(t, rec, http.StatusOK)
		if !bytes.Equal(rec.Body.Bytes(), first.zips[0].data) {
			t.Fatal("the original zip was replaced")
		}
	})
}

func TestProvider_TombstonedVersionCannotBePublishedAgain(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		s := newSigner(t, "release")
		e.registerKey(t, e.hosted.ID, s)
		e.tombstoneProvider(nsAcme, "random", "1.0.0")
		if rec := e.uploadProvider(t, e.hosted.ID, nsAcme, newRelease(t, s, "random", "1.0.0+rebuild", "linux_amd64"), "5.0"); rec.Code != http.StatusConflict {
			t.Fatalf("republish: status = %d, want 409 (body %s)", rec.Code, rec.Body.String())
		}
		requireStatus(t, e.get(e.hosted, providerVersionsPath(nsAcme, "random"), tokenOwner), http.StatusNotFound)
	})
}

// A hosted registry answers for what was published to it: everything else is
// a 404, and nothing reaches registry.terraform.io.
func TestProvider_HostedMissIsA404(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		s := newSigner(t, "release")
		e.registerKey(t, e.hosted.ID, s)
		e.mustUploadProvider(t, nsAcme, newRelease(t, s, "random", "1.0.0", "linux_amd64"), "5.0")
		for _, path := range []string{
			providerVersionsPath("hashicorp", "random"),
			providerDownloadPath("hashicorp", "random", "1.0.0", "linux", "amd64"),
			providerDownloadPath(nsAcme, "random", "9.9.9", "linux", "amd64"),
			providerDownloadPath(nsAcme, "random", "1.0.0", "windows", "amd64"),
			providerDownloadPath(nsAcme, "random", "latest", "linux", "amd64"),
		} {
			if rec := e.get(e.hosted, path, tokenOwner); rec.Code != http.StatusNotFound {
				t.Errorf("%s: status = %d, want 404", path, rec.Code)
			}
		}
		if e.upstreamHits.Load() != 0 {
			t.Fatalf("%d requests reached the upstream, want none", e.upstreamHits.Load())
		}
	})
}

func TestProvider_DownloadTokensBindTheArtifact(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		s := newSigner(t, "release")
		e.registerKey(t, e.hosted.ID, s)
		e.mustUploadProvider(t, nsAcme, newRelease(t, s, "random", "1.0.0", "linux_amd64", "darwin_arm64"), "5.0")
		e.mustUploadProvider(t, nsAcme, newRelease(t, s, "other", "1.0.0", "linux_amd64"), "5.0")
		doc := providerDownload(t, e, e.hosted, nsAcme, "random", "1.0.0", "linux", "amd64")
		last := func(u string) string { return u[strings.LastIndex(u, "/")+1:] }
		zipToken, sumsToken, sigToken := last(doc.DownloadURL), last(doc.ShasumsURL), last(doc.ShasumsSignatureURL)
		base := "/terraform/providers/v1/archive/acme/random/1.0.0"

		for name, path := range map[string]string{
			"a zip token for the SHA256SUMS route":     base + "/shasums/" + zipToken,
			"a SHA256SUMS token for the signature":     base + "/signature/" + sumsToken,
			"a signature token for the zip":            base + "/linux/amd64/" + sigToken,
			"another platform with a zip token":        base + "/darwin/arm64/" + zipToken,
			"another provider with a zip token":        "/terraform/providers/v1/archive/acme/other/1.0.0/linux/amd64/" + zipToken,
			"another version with a zip token":         "/terraform/providers/v1/archive/acme/random/2.0.0/linux/amd64/" + zipToken,
			"another namespace with a zip token":       "/terraform/providers/v1/archive/evil/random/1.0.0/linux/amd64/" + zipToken,
			"a zip token on the other registry's host": "",
		} {
			if path == "" {
				requireStatus(t, e.get(e.second, doc.DownloadURL, ""), http.StatusUnauthorized)
				continue
			}
			if rec := e.get(e.hosted, path, ""); rec.Code != http.StatusUnauthorized {
				t.Errorf("%s: status = %d, want 401", name, rec.Code)
			}
		}
		requireStatus(t, e.get(e.hosted, doc.DownloadURL, ""), http.StatusOK)
	})
}

func TestProvider_AuthTenantsAndRegistries(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		s := newSigner(t, "release")
		e.registerKey(t, e.hosted.ID, s)
		e.mustUploadProvider(t, nsAcme, newRelease(t, s, "random", "1.0.0", "linux_amd64"), "5.0")
		path := providerVersionsPath(nsAcme, "random")
		requireStatus(t, e.get(e.hosted, path, ""), http.StatusUnauthorized)
		requireStatus(t, e.get(e.hosted, path, tokenOther), http.StatusForbidden)
		requireStatus(t, e.get(e.hosted, path, tokenReader), http.StatusOK)
		// The second registry does not hold it, and signs with its own keys.
		requireStatus(t, e.get(e.second, path, tokenOwner), http.StatusNotFound)
		rec := e.uploadProvider(t, e.second.ID, nsAcme, newRelease(t, s, "random", "1.0.0", "linux_amd64"), "5.0")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("upload to a registry that does not have the key: status = %d, want 400", rec.Code)
		}
		// Uploads need the admin route's checks.
		requireStatus(t, e.uploadProvider(t, e.mirror.ID, nsAcme, newRelease(t, s, "random", "1.0.0", "linux_amd64"), "5.0"), http.StatusConflict)
	})
}

func TestProvider_LapsedLicenseRefusesUploadsOnly(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		s := newSigner(t, "release")
		e.registerKey(t, e.hosted.ID, s)
		r := newRelease(t, s, "random", "1.0.0", "linux_amd64")
		e.mustUploadProvider(t, nsAcme, r, "5.0")
		e.ent.licensed.Store(false)
		if rec := e.uploadProvider(t, e.hosted.ID, nsAcme, newRelease(t, s, "random", "1.1.0", "linux_amd64"), "5.0"); rec.Code != http.StatusForbidden {
			t.Fatalf("upload after the lapse: status = %d, want 403", rec.Code)
		}
		doc := providerDownload(t, e, e.hosted, nsAcme, "random", "1.0.0", "linux", "amd64")
		rec := e.get(e.hosted, doc.DownloadURL, "")
		requireStatus(t, rec, http.StatusOK)
		if !bytes.Equal(rec.Body.Bytes(), r.zips[0].data) {
			t.Fatal("the zip is not served after the lapse")
		}
	})
}

// Every object of a provider version is stored under the registry's prefix at
// a content-addressed key, and nowhere else.
func TestProvider_ContentAddressedLayout(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		s := newSigner(t, "release")
		e.registerKey(t, e.hosted.ID, s)
		r := newRelease(t, s, "random", "1.0.0", "linux_amd64", "darwin_arm64")
		e.mustUploadProvider(t, nsAcme, r, "5.0")

		want := map[string]bool{}
		for _, z := range r.zips {
			want[terraformpackage.BlobKey(e.hosted.ID, sha256Hex(z.data))] = true
		}
		want[terraformpackage.BlobKey(e.hosted.ID, sha256Hex(r.shasums))] = true
		want[terraformpackage.BlobKey(e.hosted.ID, sha256Hex(r.sig))] = true
		page, err := e.blobs.ListPrefix(context.Background(), registries.StoragePrefix(e.hosted.ID), "", 100)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Objects) != len(want) || e.blobs.Len() != len(want) {
			t.Fatalf("%d objects under the prefix and %d in the bucket, want exactly %d", len(page.Objects), e.blobs.Len(), len(want))
		}
		for _, o := range page.Objects {
			if !want[o.Key] {
				t.Errorf("unexpected object %s", o.Key)
			}
		}
	})
}

// A published provider keeps, for each platform archive, the key that vouched
// for the signed SHA256SUMS that lists it, and none for the files beside them.
func TestProvider_PublishKeepsTheSignatureVerdict(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.gateway.Signatures = signature.New(nil)
		s := newSigner(t, "release")
		key := e.registerKey(t, e.hosted.ID, s)
		r := newRelease(t, s, "random", "1.0.0", "linux_amd64", "darwin_arm64")
		e.mustUploadProvider(t, nsAcme, r, "5.0")

		for _, z := range r.zips {
			rec, ok, err := e.gateway.HostedVerification(context.Background(), e.tenant, terraformpackage.BlobKey(e.hosted.ID, sha256Hex(z.data)))
			if err != nil || !ok {
				t.Fatalf("%s: no record kept (ok %v, err %v)", z.name, ok, err)
			}
			if rec.State != signature.StateVerified || rec.KeyID != key.KeyID || rec.Scheme != "signature" {
				t.Errorf("%s: record = %+v, want verified by %s", z.name, rec, key.KeyID)
			}
		}
		for _, small := range [][]byte{r.shasums, r.sig} {
			if _, ok, _ := e.gateway.HostedVerification(context.Background(), e.tenant, terraformpackage.BlobKey(e.hosted.ID, sha256Hex(small))); ok {
				t.Error("a record was kept for SHA256SUMS or its signature")
			}
		}
	})
}

func TestProvider_FailedStorageWriteReleasesTheClaim(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		s := newSigner(t, "release")
		e.registerKey(t, e.hosted.ID, s)
		store := flaky(e)
		r := newRelease(t, s, "random", "1.0.0", "linux_amd64")

		store.failPut.Store(true)
		if rec := e.uploadProvider(t, e.hosted.ID, nsAcme, r, "5.0"); rec.Code != http.StatusInternalServerError {
			t.Fatalf("upload with storage down: status = %d, want 500", rec.Code)
		}
		requireStatus(t, e.get(e.hosted, providerVersionsPath(nsAcme, "random"), tokenOwner), http.StatusNotFound)
		store.failPut.Store(false)
		requireStatus(t, e.uploadProvider(t, e.hosted.ID, nsAcme, r, "5.0"), http.StatusCreated)
	})
}

func TestProvider_PackageSizeLimit(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		s := newSigner(t, "release")
		e.registerKey(t, e.hosted.ID, s)
		e.handler.MaxProviderPackageBytes = 64
		e.admin = rebuildAdmin(e)
		small := newRelease(t, s, "random", "1.0.0", "linux_amd64")
		requireStatus(t, e.uploadProvider(t, e.hosted.ID, nsAcme, small, "5.0"), http.StatusCreated)

		big := newRelease(t, s, "random", "2.0.0", "linux_amd64")
		big.zips[0].data = bytes.Repeat([]byte("x"), 65)
		big.shasums = []byte(sha256Hex(big.zips[0].data) + "  " + big.zips[0].name + "\n")
		big.sig = s.signBinary(t, big.shasums)
		if rec := e.uploadProvider(t, e.hosted.ID, nsAcme, big, "5.0"); rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("an oversize zip: status = %d, want 413 (body %s)", rec.Code, rec.Body.String())
		}
		requireStatus(t, e.get(e.hosted, providerDownloadPath(nsAcme, "random", "2.0.0", "linux", "amd64"), tokenOwner), http.StatusNotFound)
	})
}

func TestProvider_RemovedRegistryIs404(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		s := newSigner(t, "release")
		e.registerKey(t, e.hosted.ID, s)
		e.mustUploadProvider(t, nsAcme, newRelease(t, s, "random", "1.0.0", "linux_amd64"), "5.0")
		doc := providerDownload(t, e, e.hosted, nsAcme, "random", "1.0.0", "linux", "amd64")
		e.removeRegistry()
		requireStatus(t, e.get(e.hosted, providerVersionsPath(nsAcme, "random"), tokenOwner), http.StatusNotFound)
		requireStatus(t, e.get(e.hosted, doc.DownloadURL, ""), http.StatusNotFound)
	})
}
