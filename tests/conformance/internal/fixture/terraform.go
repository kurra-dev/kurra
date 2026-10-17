package fixture

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
)

// TFSigning says how a provider version's SHA256SUMS is signed. A registry
// that serves one with no signature is not usable by Terraform, so every
// version is signed.
type TFSigning int

const (
	// TFSigned is signed by the key the download metadata lists.
	TFSigned TFSigning = iota
	// TFBadSignature is signed by another key than the one it lists.
	TFBadSignature
)

// TFVersion is one published version of a provider or module.
type TFVersion struct {
	Version string
	// Age is how long before the fixture first served it the version was
	// "published"; it is the published_at of the version's document.
	Age time.Duration
}

// TFProvider is a deterministic provider served by the Terraform fixture. A
// provider with no Versions has the single version (Version, Age).
type TFProvider struct {
	Namespace string
	Type      string
	Version   string
	Age       time.Duration
	Versions  []TFVersion
	Signing   TFSigning
	// BadDigest makes SHA256SUMS list a digest other than the zip's.
	BadDigest bool
	// Size adds a deterministic payload of that many bytes to each zip.
	Size int
	// NoPublishedAt leaves the publish time out of the version's document.
	NoPublishedAt bool
}

func (p TFProvider) versions() []TFVersion {
	if len(p.Versions) > 0 {
		return p.Versions
	}
	return []TFVersion{{Version: p.Version, Age: p.Age}}
}

// TFModule is a deterministic module served by the Terraform fixture.
type TFModule struct {
	Namespace string
	Name      string
	System    string
	Version   string
	Age       time.Duration
	Size      int
	// Requires are providers ("namespace/type", by template) the module needs
	// from the registry.
	Requires []string
}

// TFProviderMarker is the content of the provider binary inside every fixture
// zip; tests read it back from the plugin directory.
func TFProviderMarker(namespace, typ, version string) string {
	return "conformance:" + namespace + "/" + typ + "@" + version
}

// TFModuleMarker is the value of the module's output, written to
// marker.txt in its archive.
func TFModuleMarker(namespace, name, system, version string) string {
	return "conformance:" + namespace + "/" + name + "/" + system + "@" + version
}

// TFPlatforms are the platforms every provider version is published for: the
// ones the client images run on.
var TFPlatforms = [][2]string{{"linux", "amd64"}, {"linux", "arm64"}}

// TerraformDefaultProviders is the standard provider set the Terraform
// scenarios use. A copy whose namespace carries a "-t<tag>" suffix is
// independent of every other copy.
func TerraformDefaultProviders() []TFProvider {
	var lookalikes []TFProvider
	for _, p := range TerraformLookalikes() {
		ns, typ, _ := strings.Cut(p, "/")
		lookalikes = append(lookalikes, TFProvider{Namespace: ns, Type: typ, Version: "1.0.0", Age: aged})
	}
	return append(lookalikes, []TFProvider{
		{Namespace: "conf", Type: "simple", Version: "1.0.0", Age: aged},
		{Namespace: "conf", Type: "badsig", Version: "1.0.0", Age: aged, Signing: TFBadSignature},
		{Namespace: "conf", Type: "invalid-integrity", Version: "1.0.0", Age: aged, BadDigest: true},
		{Namespace: "conf", Type: "fresh", Version: "1.0.0", Age: time.Hour},
		{Namespace: "conf", Type: "aged", Version: "1.0.0", Age: 3 * day},
		{Namespace: "conf", Type: "notime", Version: "1.0.0", NoPublishedAt: true},
		{Namespace: "conf", Type: "versions", Versions: []TFVersion{
			{Version: "1.0.0", Age: aged},
			{Version: "2.0.0", Age: time.Hour},
		}},
	}...)
}

// TerraformDefaultModules is the standard module set. The module lives under
// a namespace of its own: a reservation covers a whole namespace, and the
// reservation scenarios need a package it leaves alone.
func TerraformDefaultModules() []TFModule {
	return []TFModule{
		{Namespace: "conf-b", Name: "large", System: "aws", Version: "1.0.0", Age: aged, Size: 3 << 20},
		{Namespace: "conf", Name: "transitive", System: "aws", Version: "1.0.0", Age: aged, Requires: []string{"conf/simple"}},
	}
}

// TerraformLookalikes are untagged "namespace/type" names close to
// well-known providers, for the typosquat-detection scenarios.
func TerraformLookalikes() []string {
	return []string{"hashicorpp/azurerm", "hashicorppp/azurerm", "hashi-ui/azurerm"}
}

type tfKeys struct {
	good, other *openpgp.Entity
}

func newTFKeys() (*tfKeys, error) {
	cfg := &packet.Config{Algorithm: packet.PubKeyAlgoRSA, RSABits: 2048}
	good, err := openpgp.NewEntity("conformance signer", "", "signer@conformance.test", cfg)
	if err != nil {
		return nil, err
	}
	other, err := openpgp.NewEntity("conformance other", "", "other@conformance.test", cfg)
	if err != nil {
		return nil, err
	}
	return &tfKeys{good: good, other: other}, nil
}

func (k *tfKeys) armoredPublic(e *openpgp.Entity) string {
	var buf bytes.Buffer
	w, _ := armor.Encode(&buf, openpgp.PublicKeyType, nil)
	_ = e.Serialize(w)
	_ = w.Close()
	return buf.String()
}

type builtTFProvider struct {
	provider TFProvider
	versions []builtTFVersion
}

type builtTFVersion struct {
	TFVersion
	published time.Time
	zips      map[string][]byte // by platform "os_arch"
	shasums   []byte
	sig       []byte
}

type builtTFModule struct {
	module   TFModule
	version  TFVersion
	archive  []byte
	checksum string
}

// Terraform returns a handler speaking the Terraform registry protocols for
// providers and modules.
func Terraform(providers []TFProvider, modules []TFModule) (http.Handler, error) {
	keys, err := newTFKeys()
	if err != nil {
		return nil, err
	}
	h := &tfHandler{
		keys:      keys,
		providers: map[string]TFProvider{},
		modules:   map[string]TFModule{},
		builtP:    map[string]*builtTFProvider{},
		builtM:    map[string]*builtTFModule{},
	}
	for _, p := range providers {
		h.providers[p.Namespace+"/"+p.Type] = p
	}
	for _, m := range modules {
		h.modules[m.Namespace+"/"+m.Name+"/"+m.System] = m
	}
	return h, nil
}

type tfHandler struct {
	keys      *tfKeys
	providers map[string]TFProvider
	modules   map[string]TFModule

	mu     sync.Mutex
	builtP map[string]*builtTFProvider
	builtM map[string]*builtTFModule
}

// splitTag finds the template namespace of a tagged namespace.
func splitTFTag(ns string) (base, tag string) {
	if m := tagSuffix.FindStringSubmatch(ns); m != nil {
		return m[1], m[2]
	}
	return ns, ""
}

func (h *tfHandler) provider(ns, typ string) (*builtTFProvider, bool) {
	key := ns + "/" + typ
	h.mu.Lock()
	defer h.mu.Unlock()
	if b, ok := h.builtP[key]; ok {
		return b, true
	}
	tmpl, ok := h.providers[key]
	if !ok {
		base, _ := splitTFTag(ns)
		if tmpl, ok = h.providers[base+"/"+typ]; !ok {
			return nil, false
		}
	}
	tmpl.Namespace = ns
	b := h.buildProvider(tmpl)
	h.builtP[key] = b
	return b, true
}

func (h *tfHandler) module(ns, name, system string) (*builtTFModule, bool) {
	key := ns + "/" + name + "/" + system
	h.mu.Lock()
	defer h.mu.Unlock()
	if b, ok := h.builtM[key]; ok {
		return b, true
	}
	tmpl, ok := h.modules[key]
	if !ok {
		base, _ := splitTFTag(ns)
		if tmpl, ok = h.modules[base+"/"+name+"/"+system]; !ok {
			return nil, false
		}
	}
	tmpl.Namespace = ns
	_, tag := splitTFTag(ns)
	arch := tfModuleArchive(tmpl, tag)
	sum := sha256.Sum256(arch)
	b := &builtTFModule{module: tmpl, version: TFVersion{Version: tmpl.Version, Age: tmpl.Age}, archive: arch, checksum: hex.EncodeToString(sum[:])}
	h.builtM[key] = b
	return b, true
}

func (h *tfHandler) buildProvider(p TFProvider) *builtTFProvider {
	b := &builtTFProvider{provider: p}
	created := time.Now().UTC()
	for _, v := range p.versions() {
		bv := builtTFVersion{TFVersion: v, published: created.Add(-v.Age), zips: map[string][]byte{}}
		var sums bytes.Buffer
		for _, pl := range TFPlatforms {
			name := fmt.Sprintf("terraform-provider-%s_%s_%s_%s.zip", p.Type, v.Version, pl[0], pl[1])
			z := tfProviderZip(p, v.Version)
			bv.zips[pl[0]+"_"+pl[1]] = z
			sum := sha256.Sum256(z)
			digest := hex.EncodeToString(sum[:])
			if p.BadDigest {
				bad := sha256.Sum256([]byte("not the zip"))
				digest = hex.EncodeToString(bad[:])
			}
			fmt.Fprintf(&sums, "%s  %s\n", digest, name)
		}
		bv.shasums = sums.Bytes()
		switch {
		case p.Signing == TFBadSignature:
			bv.sig = h.sign(h.keys.other, bv.shasums)
		default:
			bv.sig = h.sign(h.keys.good, bv.shasums)
		}
		b.versions = append(b.versions, bv)
	}
	return b
}

func (h *tfHandler) sign(e *openpgp.Entity, msg []byte) []byte {
	var out bytes.Buffer
	_ = openpgp.DetachSign(&out, e, bytes.NewReader(msg), nil)
	return out.Bytes()
}

func tfProviderZip(p TFProvider, version string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	hdr := &zip.FileHeader{Name: fmt.Sprintf("terraform-provider-%s_v%s", p.Type, version), Method: zip.Deflate, Modified: time.Unix(1577836800, 0)}
	hdr.SetMode(0o755)
	w, _ := zw.CreateHeader(hdr)
	_, _ = w.Write([]byte(TFProviderMarker(p.Namespace, p.Type, version)))
	if p.Size > 0 {
		pw, _ := zw.CreateHeader(&zip.FileHeader{Name: "payload.dat", Method: zip.Deflate, Modified: time.Unix(1577836800, 0)})
		_, _ = pw.Write([]byte(payload(p.Namespace+"/"+p.Type, p.Size)))
	}
	_ = zw.Close()
	return buf.Bytes()
}

// The names a client reaches a hostname-addressed registry by: the scenario's
// registry is the one named like its tag, and its hostname is that under the
// stack's base domain.
const (
	tfRegistryBase = "reg.conf.test"
	tfRegistryPort = "8443"
)

func tfModuleArchive(m TFModule, tag string) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	add := func(name, content string) {
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content)), ModTime: time.Unix(1577836800, 0)})
		_, _ = tw.Write([]byte(content))
	}
	marker := TFModuleMarker(m.Namespace, m.Name, m.System, m.Version)
	main := fmt.Sprintf("output \"marker\" {\n  value = %q\n}\n", marker)
	if len(m.Requires) > 0 {
		main += "\nterraform {\n  required_providers {\n"
		for _, dep := range m.Requires {
			ns, typ, _ := strings.Cut(dep, "/")
			if tag != "" {
				ns += "-" + tag
			}
			main += fmt.Sprintf("    %s = {\n      source  = %q\n      version = \"= 1.0.0\"\n    }\n", typ, fmt.Sprintf("%s.%s:%s/%s/%s", ns, tfRegistryBase, tfRegistryPort, ns, typ))
		}
		main += "  }\n}\n"
	}
	add("main.tf", main)
	add("marker.txt", marker)
	if m.Size > 0 {
		add("payload.dat", payload(m.Namespace+"/"+m.Name, m.Size))
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func (h *tfHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	path := strings.Trim(r.URL.Path, "/")
	switch {
	case path == ".well-known/terraform.json":
		// The services sit at the paths kurra serves its own under, so a path
		// is the same on both sides of the proxy.
		writeJSON(w, map[string]string{"modules.v1": "/terraform/modules/v1/", "providers.v1": "/terraform/providers/v1/"})
	case strings.HasPrefix(path, "terraform/providers/v1/"):
		h.providerAPI(w, r, strings.Split(strings.TrimPrefix(path, "terraform/providers/v1/"), "/"))
	case strings.HasPrefix(path, "terraform/modules/v1/"):
		h.moduleAPI(w, r, strings.Split(strings.TrimPrefix(path, "terraform/modules/v1/"), "/"))
	case strings.HasPrefix(path, "files/providers/"):
		h.providerFile(w, r, strings.Split(strings.TrimPrefix(path, "files/providers/"), "/"))
	case strings.HasPrefix(path, "files/modules/"):
		h.moduleFile(w, r, strings.Split(strings.TrimPrefix(path, "files/modules/"), "/"))
	default:
		http.NotFound(w, r)
	}
}

// providerAPI: {ns}/{type}/versions, {ns}/{type}/{version} and
// {ns}/{type}/{version}/download/{os}/{arch}.
func (h *tfHandler) providerAPI(w http.ResponseWriter, r *http.Request, parts []string) {
	if len(parts) < 3 {
		http.NotFound(w, r)
		return
	}
	b, ok := h.provider(parts[0], parts[1])
	if !ok {
		jsonError(w, http.StatusNotFound, "provider not found")
		return
	}
	switch {
	case len(parts) == 3 && parts[2] == "versions":
		var versions []map[string]any
		for _, v := range b.versions {
			var platforms []map[string]string
			for _, pl := range TFPlatforms {
				platforms = append(platforms, map[string]string{"os": pl[0], "arch": pl[1]})
			}
			versions = append(versions, map[string]any{"version": v.Version, "protocols": []string{"5.0"}, "platforms": platforms})
		}
		writeJSONWithETag(w, r, map[string]any{"versions": versions})
	case len(parts) == 3:
		if v, ok := b.version(parts[2]); ok {
			doc := map[string]any{"version": v.Version}
			if !b.provider.NoPublishedAt {
				doc["published_at"] = v.published.Format(time.RFC3339)
			}
			writeJSON(w, doc)
			return
		}
		jsonError(w, http.StatusNotFound, "version not found")
	case len(parts) == 6 && parts[3] == "download":
		v, ok := b.version(parts[2])
		if !ok {
			jsonError(w, http.StatusNotFound, "version not found")
			return
		}
		z, ok := v.zips[parts[4]+"_"+parts[5]]
		if !ok {
			jsonError(w, http.StatusNotFound, "platform not found")
			return
		}
		sum := sha256.Sum256(z)
		base := fmt.Sprintf("/files/providers/%s/%s/%s/", parts[0], parts[1], v.Version)
		name := fmt.Sprintf("terraform-provider-%s_%s_%s_%s.zip", parts[1], v.Version, parts[4], parts[5])
		doc := map[string]any{
			"protocols": []string{"5.0"}, "os": parts[4], "arch": parts[5], "filename": name,
			"download_url": base + name, "shasum": hex.EncodeToString(sum[:]),
		}
		{
			doc["shasums_url"] = base + "SHA256SUMS"
			doc["shasums_signature_url"] = base + "SHA256SUMS.sig"
			doc["signing_keys"] = map[string]any{"gpg_public_keys": []map[string]string{{
				"key_id": fmt.Sprintf("%X", h.keys.good.PrimaryKey.KeyId), "ascii_armor": h.keys.armoredPublic(h.keys.good),
			}}}
		}
		writeJSON(w, doc)
	default:
		http.NotFound(w, r)
	}
}

func (b *builtTFProvider) version(v string) (builtTFVersion, bool) {
	for _, x := range b.versions {
		if x.Version == v {
			return x, true
		}
	}
	return builtTFVersion{}, false
}

// providerFile: {ns}/{type}/{version}/{file}.
func (h *tfHandler) providerFile(w http.ResponseWriter, r *http.Request, parts []string) {
	if len(parts) != 4 {
		http.NotFound(w, r)
		return
	}
	b, ok := h.provider(parts[0], parts[1])
	if !ok {
		http.NotFound(w, r)
		return
	}
	v, ok := b.version(parts[2])
	if !ok {
		http.NotFound(w, r)
		return
	}
	file := parts[3]
	switch {
	case file == "SHA256SUMS":
		_, _ = w.Write(v.shasums)
	case file == "SHA256SUMS.sig" && v.sig != nil:
		_, _ = w.Write(v.sig)
	case strings.HasSuffix(file, ".zip"):
		for plat, z := range v.zips {
			if strings.HasSuffix(file, "_"+plat+".zip") {
				w.Header().Set("Content-Length", fmt.Sprint(len(z)))
				_, _ = w.Write(z)
				return
			}
		}
		http.NotFound(w, r)
	default:
		http.NotFound(w, r)
	}
}

// moduleAPI: {ns}/{name}/{system}/versions, /{version} and
// /{version}/download.
func (h *tfHandler) moduleAPI(w http.ResponseWriter, r *http.Request, parts []string) {
	if len(parts) < 4 {
		http.NotFound(w, r)
		return
	}
	b, ok := h.module(parts[0], parts[1], parts[2])
	if !ok {
		jsonError(w, http.StatusNotFound, "module not found")
		return
	}
	source := parts[0] + "/" + parts[1] + "/" + parts[2]
	switch {
	case len(parts) == 4 && parts[3] == "versions":
		writeJSONWithETag(w, r, map[string]any{"modules": []map[string]any{{"source": source, "versions": []map[string]string{{"version": b.version.Version}}}}})
	case len(parts) == 4 && parts[3] == b.version.Version:
		published := time.Now().UTC().Add(-b.version.Age)
		writeJSON(w, map[string]any{"version": b.version.Version, "published_at": published.Format(time.RFC3339)})
	case len(parts) == 5 && parts[3] == b.version.Version && parts[4] == "download":
		w.Header().Set("X-Terraform-Get", fmt.Sprintf("/files/modules/%s/%s.tar.gz?archive=tar.gz&checksum=sha256:%s", source, b.version.Version, b.checksum))
		w.WriteHeader(http.StatusNoContent)
	default:
		jsonError(w, http.StatusNotFound, "version not found")
	}
}

// moduleFile: {ns}/{name}/{system}/{version}.tar.gz.
func (h *tfHandler) moduleFile(w http.ResponseWriter, r *http.Request, parts []string) {
	if len(parts) != 4 {
		http.NotFound(w, r)
		return
	}
	b, ok := h.module(parts[0], parts[1], parts[2])
	if !ok || parts[3] != b.version.Version+".tar.gz" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Length", fmt.Sprint(len(b.archive)))
	_, _ = w.Write(b.archive)
}

func jsonError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string][]string{"errors": {msg}})
}
