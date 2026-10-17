package fixture

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/md5" //nolint:gosec // the compact index names a document by its md5
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// GemVersion is one published version of a gem.
type GemVersion struct {
	Version string
	// Deps are the gems this version depends on, by name, with a requirement.
	Deps map[string]string
	// Age is how long before the gem was first served this version was
	// "published"; it becomes created_at in the compact index.
	Age time.Duration
}

// GemPackage is a deterministic gem served by the RubyGems fixture. A gem
// with no Versions has the single version (Version, Deps, Age).
type GemPackage struct {
	Name     string
	Version  string
	Deps     map[string]string
	Age      time.Duration
	Versions []GemVersion
	// BadChecksum makes the compact index advertise a sha256 that does not
	// match the .gem.
	BadChecksum bool
	// NoTime leaves created_at out of the compact index.
	NoTime bool
	// BadAttestation publishes a build attestation, at the attestations API,
	// that does not verify.
	BadAttestation bool
	// Size adds a deterministic incompressible payload of that many bytes.
	Size int
}

func (p GemPackage) versions() []GemVersion {
	if len(p.Versions) > 0 {
		return p.Versions
	}
	return []GemVersion{{Version: p.Version, Deps: p.Deps, Age: p.Age}}
}

// GemMarker is the marker a fixture gem's library carries; tests read it back
// from the installed gem to prove the right bytes were installed.
func GemMarker(name, version string) string { return "conformance:" + name + "@" + version }

// GemLibrary is the file name of a gem's library.
func GemLibrary(name string) string { return "lib/" + strings.ReplaceAll(name, "-", "_") + ".rb" }

// GemDefaultPackages is the standard gem set the RubyGems scenarios use. Every
// name can also be requested with a "-t<tag>" suffix, which yields an
// independent copy (dependencies carry the same suffix).
func GemDefaultPackages() []GemPackage {
	var lookalikes []GemPackage
	for _, name := range GemLookalikeNames() {
		lookalikes = append(lookalikes, GemPackage{Name: name, Version: "1.0.0", Age: aged})
	}
	return append(lookalikes, []GemPackage{
		{Name: "conf-simple", Version: "1.0.0", Age: aged},
		{Name: "conf-transitive", Version: "1.0.0", Age: aged, Deps: map[string]string{"conf-simple": ">= 1.0"}},
		{Name: "conf-large", Version: "1.0.0", Age: aged, Size: 3 << 20},
		{Name: "conf-invalid-integrity", Version: "1.0.0", Age: aged, BadChecksum: true},
		{Name: "conf-bad-attestation", Version: "1.0.0", Age: aged, BadAttestation: true},
		{Name: "conf-fresh", Version: "1.0.0", Age: time.Hour},
		{Name: "conf-aged", Version: "1.0.0", Age: 3 * day},
		{Name: "conf-notime", Version: "1.0.0", NoTime: true},
		{Name: "conf-versions", Versions: []GemVersion{
			{Version: "1.0.0", Age: aged},
			{Version: "2.0.0", Age: time.Hour},
		}},
	}...)
}

// GemLookalikeNames are untagged gem names close to well-known gems, for the
// typosquat-detection scenarios. They are served as ordinary old gems.
func GemLookalikeNames() []string {
	return []string{"rials", "nokogirriu", "nokogiri-ui"}
}

type builtGemVersion struct {
	GemVersion
	data     []byte
	checksum string
}

type builtGem struct {
	pkg      GemPackage
	versions []builtGemVersion
	created  time.Time
}

// RubyGems returns a handler speaking the compact index protocol for
// templates.
func RubyGems(templates []GemPackage) http.Handler {
	byName := map[string]GemPackage{}
	for _, p := range templates {
		byName[p.Name] = p
	}
	return &gemHandler{templates: byName, built: map[string]*builtGem{}}
}

type gemHandler struct {
	templates map[string]GemPackage
	// tag is the tag of the scenario in progress.
	tag func() string

	mu    sync.Mutex
	built map[string]*builtGem
}

// bindConfig lets the handler list the scenario's copies of the gems.
func (h *gemHandler) bindConfig(get func() Config) { h.tag = func() string { return get().Tag } }

func (h *gemHandler) lookup(name string) (*builtGem, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if b, ok := h.built[name]; ok {
		return b, true
	}
	tmpl, tag, ok := h.template(name)
	if !ok {
		return nil, false
	}
	b := buildGem(tmpl, name, tag, h.templates)
	h.built[name] = b
	return b, true
}

func (h *gemHandler) template(name string) (GemPackage, string, bool) {
	if t, ok := h.templates[name]; ok {
		return t, "", true
	}
	if m := tagSuffix.FindStringSubmatch(name); m != nil {
		if t, ok := h.templates[m[1]]; ok {
			return t, m[2], true
		}
	}
	return GemPackage{}, "", false
}

func (h *gemHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch {
	case len(parts) == 1 && parts[0] == "names":
		h.names(w)
	case len(parts) == 1 && parts[0] == "versions":
		h.versions(w)
	case len(parts) == 2 && parts[0] == "info":
		h.info(w, r, parts[1])
	case len(parts) == 2 && parts[0] == "gems" && strings.HasSuffix(parts[1], ".gem"):
		h.gem(w, r, strings.TrimSuffix(parts[1], ".gem"))
	case len(parts) == 4 && parts[0] == "api" && parts[1] == "v1" && parts[2] == "attestations" && strings.HasSuffix(parts[3], ".json"):
		h.attestations(w, r, strings.TrimSuffix(parts[3], ".json"))
	default:
		http.NotFound(w, r)
	}
}

// names lists the gem names the fixture knows by their templates; a tagged
// copy is served without being listed.
func (h *gemHandler) names(w http.ResponseWriter) {
	names := make([]string, 0, len(h.templates))
	for n := range h.templates {
		names = append(names, n)
	}
	sort.Strings(names)
	_, _ = w.Write([]byte("---\n" + strings.Join(names, "\n") + "\n"))
}

// versions lists every gem built so far with its versions and the md5 of its
// info document.
func (h *gemHandler) versions(w http.ResponseWriter) {
	// Bundler looks a gem up in this list before it asks for it, so every
	// template is listed, and its copy for the scenario in progress.
	tag := ""
	if h.tag != nil {
		tag = h.tag()
	}
	for name := range h.templates {
		h.lookup(name)
		if tag != "" {
			h.lookup(name + "-" + tag)
		}
	}
	h.mu.Lock()
	names := make([]string, 0, len(h.built))
	for n := range h.built {
		names = append(names, n)
	}
	sort.Strings(names)
	var out strings.Builder
	out.WriteString("created_at: 2020-01-01T00:00:00Z\n---\n")
	for _, n := range names {
		b := h.built[n]
		var vs []string
		for _, v := range b.versions {
			vs = append(vs, v.Version)
		}
		sum := md5.Sum(infoDocument(b)) //nolint:gosec // the compact index's own digest
		fmt.Fprintf(&out, "%s %s %s\n", n, strings.Join(vs, ","), hex.EncodeToString(sum[:]))
	}
	h.mu.Unlock()
	if tag != "" {
		// Listed but never served: Bundler asks for its info document and is
		// answered 404.
		fmt.Fprintf(&out, "conf-missing-%s 1.0.0 %032x\n", tag, 0)
	}
	_, _ = w.Write([]byte(out.String()))
}

// infoDocument is one gem's compact-index document: a line per version with
// its dependencies and requirements.
func infoDocument(b *builtGem) []byte {
	var out bytes.Buffer
	out.WriteString("---\n")
	for _, v := range b.versions {
		deps := make([]string, 0, len(v.Deps))
		for dep := range v.Deps {
			deps = append(deps, dep)
		}
		sort.Strings(deps)
		for i, dep := range deps {
			deps[i] = dep + ":" + strings.ReplaceAll(v.Deps[dep], ", ", "&")
		}
		checksum := v.checksum
		if b.pkg.BadChecksum {
			sum := sha256.Sum256([]byte("not the gem"))
			checksum = hex.EncodeToString(sum[:])
		}
		reqs := "checksum:" + checksum + ",ruby:>= 0"
		if !b.pkg.NoTime {
			reqs += ",created_at:" + b.created.Add(-v.Age).Format(time.RFC3339)
		}
		fmt.Fprintf(&out, "%s %s|%s\n", v.Version, strings.Join(deps, ","), reqs)
	}
	return out.Bytes()
}

func (h *gemHandler) info(w http.ResponseWriter, r *http.Request, name string) {
	b, ok := h.lookup(name)
	if !ok {
		http.NotFound(w, r)
		return
	}
	body := infoDocument(b)
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	_, _ = w.Write(body)
}

func (h *gemHandler) gem(w http.ResponseWriter, r *http.Request, full string) {
	i := strings.LastIndex(full, "-")
	if i <= 0 {
		http.NotFound(w, r)
		return
	}
	b, ok := h.lookup(full[:i])
	if !ok {
		http.NotFound(w, r)
		return
	}
	for _, v := range b.versions {
		if v.Version == full[i+1:] {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Length", fmt.Sprint(len(v.data)))
			_, _ = w.Write(v.data)
			return
		}
	}
	http.NotFound(w, r)
}

// attestations serves the Sigstore bundles published for a gem version: none
// for most, and for a gem that publishes a bad attestation, a bundle that
// cannot be verified.
func (h *gemHandler) attestations(w http.ResponseWriter, r *http.Request, full string) {
	i := strings.LastIndex(full, "-")
	if i <= 0 {
		http.NotFound(w, r)
		return
	}
	b, ok := h.lookup(full[:i])
	if !ok || !b.pkg.BadAttestation {
		writeJSON(w, []any{})
		return
	}
	writeJSON(w, []map[string]any{{"mediaType": "application/vnd.dev.sigstore.bundle.v0.3+json", "verificationMaterial": map[string]any{}, "dsseEnvelope": map[string]any{}}})
}

// buildGem instantiates tmpl as name (a tagged copy when tag is set).
func buildGem(tmpl GemPackage, name, tag string, all map[string]GemPackage) *builtGem {
	p := tmpl
	p.Name = name
	b := &builtGem{pkg: p, created: time.Now().UTC()}
	for _, v := range tmpl.versions() {
		if tag != "" && len(v.Deps) > 0 {
			deps := make(map[string]string, len(v.Deps))
			for dep, req := range v.Deps {
				if _, ok := all[dep]; ok {
					dep += "-" + tag
				}
				deps[dep] = req
			}
			v.Deps = deps
		}
		b.versions = append(b.versions, buildGemFile(p, v))
	}
	return b
}

func gemSpec(p GemPackage, v GemVersion) string {
	var spec strings.Builder
	fmt.Fprintf(&spec, "--- !ruby/object:Gem::Specification\nname: %s\nversion: !ruby/object:Gem::Version\n  version: %s\nplatform: ruby\nauthors:\n- conformance\nautorequire:\nbindir: bin\ncert_chain: []\ndate: 2020-01-01 00:00:00.000000000 Z\n", p.Name, v.Version)
	deps := make([]string, 0, len(v.Deps))
	for dep := range v.Deps {
		deps = append(deps, dep)
	}
	sort.Strings(deps)
	if len(deps) == 0 {
		spec.WriteString("dependencies: []\n")
	} else {
		spec.WriteString("dependencies:\n")
		for _, dep := range deps {
			fmt.Fprintf(&spec, "- !ruby/object:Gem::Dependency\n  name: %[1]s\n  requirement: !ruby/object:Gem::Requirement\n    requirements:\n    - - \">=\"\n      - !ruby/object:Gem::Version\n        version: '1.0'\n  type: :runtime\n  prerelease: false\n  version_requirements: !ruby/object:Gem::Requirement\n    requirements:\n    - - \">=\"\n      - !ruby/object:Gem::Version\n        version: '1.0'\n", dep)
		}
	}
	files := []string{GemLibrary(p.Name)}
	if p.Size > 0 {
		files = append(files, "lib/payload.bin")
	}
	spec.WriteString("description: conformance fixture\nemail:\nexecutables: []\nextensions: []\nextra_rdoc_files: []\nfiles:\n")
	for _, f := range files {
		fmt.Fprintf(&spec, "- %s\n", f)
	}
	spec.WriteString("homepage:\nlicenses: []\nmetadata: {}\npost_install_message:\nrdoc_options: []\nrequire_paths:\n- lib\n")
	spec.WriteString("required_ruby_version: !ruby/object:Gem::Requirement\n  requirements:\n  - - \">=\"\n    - !ruby/object:Gem::Version\n      version: '0'\n")
	spec.WriteString("required_rubygems_version: !ruby/object:Gem::Requirement\n  requirements:\n  - - \">=\"\n    - !ruby/object:Gem::Version\n      version: '0'\n")
	spec.WriteString("requirements: []\nrubygems_version: 3.0.0\nsigning_key:\nspecification_version: 4\nsummary: conformance fixture\ntest_files: []\n")
	return spec.String()
}

func tarBytes(entries [][2]string) []byte {
	var raw bytes.Buffer
	tw := tar.NewWriter(&raw)
	for _, e := range entries {
		_ = tw.WriteHeader(&tar.Header{Name: e[0], Mode: 0o644, Size: int64(len(e[1])), ModTime: time.Unix(0, 0)})
		_, _ = tw.Write([]byte(e[1]))
	}
	_ = tw.Close()
	return raw.Bytes()
}

func gzipBytes(data []byte) []byte {
	var out bytes.Buffer
	gz, _ := gzip.NewWriterLevel(&out, gzip.BestSpeed)
	_, _ = gz.Write(data)
	_ = gz.Close()
	return out.Bytes()
}

func buildGemFile(p GemPackage, v GemVersion) builtGemVersion {
	library := fmt.Sprintf("CONFORMANCE_MARKER = %q\n", GemMarker(p.Name, v.Version))
	data := [][2]string{{GemLibrary(p.Name), library}}
	if p.Size > 0 {
		data = append(data, [2]string{"lib/payload.bin", payload(p.Name, p.Size)})
	}
	gem := tarBytes([][2]string{
		{"metadata.gz", string(gzipBytes([]byte(gemSpec(p, v))))},
		{"data.tar.gz", string(gzipBytes(tarBytes(data)))},
	})
	sum := sha256.Sum256(gem)
	return builtGemVersion{GemVersion: v, data: gem, checksum: hex.EncodeToString(sum[:])}
}
