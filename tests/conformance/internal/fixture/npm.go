package fixture

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha1" //nolint:gosec // npm's legacy shasum field
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// NPMVersion is one published version of a package.
type NPMVersion struct {
	Version string
	Deps    map[string]string
	// Age is how long before the package was first served this version was
	// "published"; it becomes the packument's time entry.
	Age time.Duration
}

// NPMPackage is a deterministic package served by the npm fixture. A package
// with no Versions has the single version (Version, Deps, Age).
type NPMPackage struct {
	Name     string
	Version  string
	Deps     map[string]string
	Age      time.Duration
	Versions []NPMVersion
	// Files are extra package files (path under package/ -> content).
	Files map[string]string
	// BadIntegrity makes the packument advertise a digest that does not match
	// the tarball.
	BadIntegrity bool
	// NoTime omits the packument's time map, so no release date is known.
	NoTime bool
	// Size adds a deterministic incompressible payload of that many bytes.
	Size int
}

func (p NPMPackage) versions() []NPMVersion {
	if len(p.Versions) > 0 {
		return p.Versions
	}
	return []NPMVersion{{Version: p.Version, Deps: p.Deps, Age: p.Age}}
}

// NPMMarker is the content of package/MARKER in every fixture tarball; tests
// read it back from node_modules to prove the right bytes were installed.
func NPMMarker(name, version string) string { return "conformance:" + name + "@" + version + "\n" }

const (
	day  = 24 * time.Hour
	aged = 400 * day
)

// NPMDefaultPackages is the standard package set the npm scenarios use. Every
// name can also be requested with a "-t<tag>" suffix, which yields an
// independent copy (dependencies carry the same suffix); scenarios use that
// to keep one another's cached and recorded state apart on a shared stack.
func NPMDefaultPackages() []NPMPackage {
	return append(append([]NPMPackage(nil), lookalikes...), []NPMPackage{
		{Name: "conf-simple", Version: "1.0.0", Age: aged},
		{Name: "@conf/scoped", Version: "1.0.0", Age: aged},
		{Name: "conf-transitive", Version: "1.0.0", Age: aged, Deps: map[string]string{
			"conf-simple":  "^1.0.0",
			"@conf/scoped": "^1.0.0",
		}},
		{Name: "conf-large", Version: "1.0.0", Age: aged, Size: 3 << 20},
		{Name: "conf-invalid-integrity", Version: "1.0.0", Age: aged, BadIntegrity: true},
		{Name: "conf-fresh", Version: "1.0.0", Age: time.Hour},
		{Name: "conf-aged", Version: "1.0.0", Age: 3 * day},
		{Name: "conf-notime", Version: "1.0.0", NoTime: true},
		{Name: "conf-versions", Versions: []NPMVersion{
			{Version: "1.0.0", Age: aged},
			{Version: "2.0.0", Age: time.Hour},
		}},
	}...)
}

// NPMLookalikeNames are untagged package names close to well-known packages,
// for the typosquat-detection scenarios. They are served as ordinary old
// packages.
func NPMLookalikeNames() []string {
	// lodahs: one edit from lodash (blocked). reactjs: two edits from react
	// (warned). chalk-ui: only shares a prefix with chalk (clean).
	return []string{"lodahs", "reactjs", "chalk-ui"}
}

func init() {
	for _, name := range NPMLookalikeNames() {
		lookalikes = append(lookalikes, NPMPackage{Name: name, Version: "1.0.0", Age: aged})
	}
}

var lookalikes []NPMPackage

type builtVersion struct {
	NPMVersion
	tarball   []byte
	integrity string
	shasum    string
}

type builtPackage struct {
	pkg      NPMPackage
	versions []builtVersion
	created  time.Time
}

var tagSuffix = regexp.MustCompile(`^(.+)-(t[a-z0-9]+)$`)

// NPM returns a handler speaking the npm registry protocol for templates.
func NPM(templates []NPMPackage) http.Handler {
	byName := map[string]NPMPackage{}
	for _, p := range templates {
		byName[p.Name] = p
	}
	return &npmHandler{templates: byName, built: map[string]*builtPackage{}}
}

type npmHandler struct {
	templates map[string]NPMPackage

	mu    sync.Mutex
	built map[string]*builtPackage

	advisories func() map[string][]Advisory
}

// bindConfig lets the handler answer the advisories endpoint from the
// server's live configuration.
func (h *npmHandler) bindConfig(get func() Config) {
	h.advisories = func() map[string][]Advisory { return get().Advisories }
}

// lookup builds (once) the package called name, or reports false.
func (h *npmHandler) lookup(name string) (*builtPackage, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if b, ok := h.built[name]; ok {
		return b, true
	}
	tmpl, tag, ok := h.template(name)
	if !ok {
		return nil, false
	}
	b := buildNPM(tmpl, name, tag, h.templates)
	h.built[name] = b
	return b, true
}

func (h *npmHandler) template(name string) (NPMPackage, string, bool) {
	if t, ok := h.templates[name]; ok {
		return t, "", true
	}
	if m := tagSuffix.FindStringSubmatch(name); m != nil {
		if t, ok := h.templates[m[1]]; ok {
			return t, m[2], true
		}
	}
	return NPMPackage{}, "", false
}

func (h *npmHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost && r.URL.Path == "/-/npm/v1/security/advisories/bulk" {
		h.advisoriesBulk(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/")
	if path == "-/ping" {
		writeJSON(w, map[string]any{})
		return
	}
	if name, file, ok := strings.Cut(path, "/-/"); ok {
		h.tarball(w, name, file)
		return
	}
	name, err := url.PathUnescape(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	b, ok := h.lookup(name)
	if !ok {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"Not found"}`))
		return
	}
	h.packument(w, r, b)
}

func (h *npmHandler) packument(w http.ResponseWriter, r *http.Request, b *builtPackage) {
	base := "http://" + r.Host
	if r.TLS != nil {
		base = "https://" + r.Host
	}
	p := b.pkg
	versions := map[string]any{}
	times := map[string]string{"created": b.created.Format(time.RFC3339Nano), "modified": b.created.Format(time.RFC3339Nano)}
	var latest string
	for _, v := range b.versions {
		integrity := v.integrity
		if p.BadIntegrity {
			sum := sha512.Sum512([]byte("not the tarball"))
			integrity = "sha512-" + base64.StdEncoding.EncodeToString(sum[:])
		}
		doc := map[string]any{
			"name":    p.Name,
			"version": v.Version,
			"dist": map[string]any{
				"tarball":   fmt.Sprintf("%s/%s/-/%s", base, p.Name, tarballName(p.Name, v.Version)),
				"integrity": integrity,
				"shasum":    v.shasum,
			},
		}
		if len(v.Deps) > 0 {
			doc["dependencies"] = v.Deps
		}
		versions[v.Version] = doc
		times[v.Version] = b.created.Add(-v.Age).Format(time.RFC3339Nano)
		latest = v.Version
	}
	out := map[string]any{
		"name":      p.Name,
		"dist-tags": map[string]string{"latest": latest},
		"versions":  versions,
	}
	if !p.NoTime {
		out["time"] = times
	}
	writeJSONWithETag(w, r, out)
}

// writeJSONWithETag answers like the public registry: the document carries
// an ETag, and a request naming it in If-None-Match gets a bodiless 304.
func writeJSONWithETag(w http.ResponseWriter, r *http.Request, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

func (h *npmHandler) tarball(w http.ResponseWriter, name, file string) {
	name, _ = url.PathUnescape(name)
	b, ok := h.lookup(name)
	if !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	for _, v := range b.versions {
		if file == tarballName(b.pkg.Name, v.Version) {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Length", fmt.Sprint(len(v.tarball)))
			_, _ = w.Write(v.tarball)
			return
		}
	}
	http.Error(w, "not found", http.StatusNotFound)
}

// advisoriesBulk answers npm's bulk advisory query from the configured
// advisories, for any version of a named package.
func (h *npmHandler) advisoriesBulk(w http.ResponseWriter, r *http.Request) {
	var req map[string][]string
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	var configured map[string][]Advisory
	if h.advisories != nil {
		configured = h.advisories()
	}
	out := map[string][]Advisory{}
	for name := range req {
		if advs := configured[name]; len(advs) > 0 {
			out[name] = advs
		}
	}
	writeJSON(w, out)
}

func tarballName(name, version string) string {
	base := name
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	return base + "-" + version + ".tgz"
}

// buildNPM instantiates tmpl as name (a tagged copy when tag is set).
func buildNPM(tmpl NPMPackage, name, tag string, all map[string]NPMPackage) *builtPackage {
	p := tmpl
	p.Name = name
	now := time.Now().UTC()
	b := &builtPackage{pkg: p, created: now}
	for _, v := range tmpl.versions() {
		if tag != "" && len(v.Deps) > 0 {
			deps := make(map[string]string, len(v.Deps))
			for dep, rng := range v.Deps {
				if _, ok := all[dep]; ok {
					dep += "-" + tag
				}
				deps[dep] = rng
			}
			v.Deps = deps
		}
		b.versions = append(b.versions, buildVersion(p, v))
	}
	return b
}

func buildVersion(p NPMPackage, v NPMVersion) builtVersion {
	manifest := map[string]any{"name": p.Name, "version": v.Version}
	if len(v.Deps) > 0 {
		manifest["dependencies"] = v.Deps
	}
	mj, _ := json.Marshal(manifest)
	files := map[string]string{
		"package.json": string(mj),
		"MARKER":       NPMMarker(p.Name, v.Version),
		"index.js":     "module.exports = " + fmt.Sprintf("%q", p.Name) + ";\n",
	}
	maps.Copy(files, p.Files)
	if p.Size > 0 {
		files["payload.bin"] = payload(p.Name, p.Size)
	}

	var buf bytes.Buffer
	gz, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	tw := tar.NewWriter(gz)
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		_ = tw.WriteHeader(&tar.Header{
			Name:    "package/" + n,
			Mode:    0o644,
			Size:    int64(len(files[n])),
			ModTime: time.Unix(0, 0),
		})
		_, _ = tw.Write([]byte(files[n]))
	}
	_ = tw.Close()
	_ = gz.Close()

	sum512 := sha512.Sum512(buf.Bytes())
	sum1 := sha1.Sum(buf.Bytes()) //nolint:gosec // npm's legacy shasum field
	return builtVersion{
		NPMVersion: v,
		tarball:    buf.Bytes(),
		integrity:  "sha512-" + base64.StdEncoding.EncodeToString(sum512[:]),
		shasum:     hex.EncodeToString(sum1[:]),
	}
}

// payload returns n deterministic, incompressible bytes derived from seed.
func payload(seed string, n int) string {
	var s [32]byte
	copy(s[:], seed)
	rng := rand.New(rand.NewChaCha8(s))
	b := make([]byte, n)
	for i := 0; i < n; i += 8 {
		v := rng.Uint64()
		for j := 0; j < 8 && i+j < n; j++ {
			b[i+j] = byte(v >> (8 * j))
		}
	}
	return string(b)
}
