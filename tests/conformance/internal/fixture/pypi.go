package fixture

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"html"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// PyPIVersion is one published version of a project.
type PyPIVersion struct {
	Version string
	// Deps are the projects this version requires, by name, with a version
	// specifier.
	Deps map[string]string
	// Age is how long before the project was first served this version was
	// "published"; it becomes the file's upload-time.
	Age time.Duration
}

// PyPIPackage is a deterministic project served by the PyPI fixture. A project
// with no Versions has the single version (Version, Deps, Age).
type PyPIPackage struct {
	Name     string
	Version  string
	Deps     map[string]string
	Age      time.Duration
	Versions []PyPIVersion
	// BadHash makes the index advertise a sha256 that does not match the file.
	BadHash bool
	// NoTime leaves upload-time out of the index.
	NoTime bool
	// BadAttestation publishes a build attestation, at the integrity API, that
	// does not verify.
	BadAttestation bool
	// Size adds a deterministic incompressible payload of that many bytes.
	Size int
}

func (p PyPIPackage) versions() []PyPIVersion {
	if len(p.Versions) > 0 {
		return p.Versions
	}
	return []PyPIVersion{{Version: p.Version, Deps: p.Deps, Age: p.Age}}
}

// PyPIMarker is the content of the MARKER file in every fixture wheel; tests
// read it back from the installed package to prove the right bytes arrived.
func PyPIMarker(name, version string) string { return "conformance:" + name + "@" + version + "\n" }

// PyPIModule is the importable name of a project: its normalized name with
// underscores.
func PyPIModule(name string) string { return strings.ReplaceAll(NormalizePyPI(name), "-", "_") }

var pypiSeparators = regexp.MustCompile(`[-_.]+`)

// NormalizePyPI applies PEP 503's name normalization.
func NormalizePyPI(name string) string {
	return strings.ToLower(pypiSeparators.ReplaceAllString(name, "-"))
}

// PyPIWheelName is the file name of a project's pure-Python wheel.
func PyPIWheelName(name, version string) string {
	return PyPIModule(name) + "-" + version + "-py3-none-any.whl"
}

// PyPIDefaultPackages is the standard project set the PyPI scenarios use.
// Every name can also be requested with a "-t<tag>" suffix, which yields an
// independent copy (dependencies carry the same suffix).
func PyPIDefaultPackages() []PyPIPackage {
	var lookalikes []PyPIPackage
	for _, name := range PyPILookalikeNames() {
		lookalikes = append(lookalikes, PyPIPackage{Name: name, Version: "1.0.0", Age: aged})
	}
	return append(lookalikes, []PyPIPackage{
		{Name: "conf-simple", Version: "1.0.0", Age: aged},
		{Name: "conf-transitive", Version: "1.0.0", Age: aged, Deps: map[string]string{"conf-simple": ">=1.0"}},
		{Name: "conf-large", Version: "1.0.0", Age: aged, Size: 3 << 20},
		{Name: "conf-invalid-integrity", Version: "1.0.0", Age: aged, BadHash: true},
		{Name: "conf-bad-attestation", Version: "1.0.0", Age: aged, BadAttestation: true},
		{Name: "conf-fresh", Version: "1.0.0", Age: time.Hour},
		{Name: "conf-aged", Version: "1.0.0", Age: 3 * day},
		{Name: "conf-notime", Version: "1.0.0", NoTime: true},
		{Name: "conf-versions", Versions: []PyPIVersion{
			{Version: "1.0.0", Age: aged},
			{Version: "2.0.0", Age: time.Hour},
		}},
	}...)
}

// PyPILookalikeNames are untagged project names close to well-known projects,
// for the typosquat-detection scenarios. They are served as ordinary old
// projects.
func PyPILookalikeNames() []string {
	return []string{"reqeusts", "reqeuestss", "requests-ui"}
}

type builtWheel struct {
	PyPIVersion
	data []byte
	hash string
}

type builtPyPIPackage struct {
	pkg      PyPIPackage
	versions []builtWheel
	created  time.Time
}

// PyPI returns a handler speaking the simple repository protocol for
// templates.
func PyPI(templates []PyPIPackage) http.Handler {
	byName := map[string]PyPIPackage{}
	for _, p := range templates {
		byName[NormalizePyPI(p.Name)] = p
	}
	return &pypiHandler{templates: byName, built: map[string]*builtPyPIPackage{}}
}

type pypiHandler struct {
	templates map[string]PyPIPackage

	mu    sync.Mutex
	built map[string]*builtPyPIPackage
}

func (h *pypiHandler) lookup(name string) (*builtPyPIPackage, bool) {
	name = NormalizePyPI(name)
	h.mu.Lock()
	defer h.mu.Unlock()
	if b, ok := h.built[name]; ok {
		return b, true
	}
	tmpl, tag, ok := h.template(name)
	if !ok {
		return nil, false
	}
	b := buildPyPI(tmpl, name, tag, h.templates)
	h.built[name] = b
	return b, true
}

func (h *pypiHandler) template(name string) (PyPIPackage, string, bool) {
	if t, ok := h.templates[name]; ok {
		return t, "", true
	}
	if m := tagSuffix.FindStringSubmatch(name); m != nil {
		if t, ok := h.templates[m[1]]; ok {
			return t, m[2], true
		}
	}
	return PyPIPackage{}, "", false
}

func (h *pypiHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch {
	case len(parts) == 2 && parts[0] == "simple":
		h.index(w, r, parts[1])
	case len(parts) == 3 && parts[0] == "packages":
		h.file(w, r, parts[1], parts[2])
	case len(parts) == 5 && parts[0] == "integrity" && parts[4] == "provenance":
		h.provenance(w, r, parts[1], parts[2], parts[3])
	default:
		http.NotFound(w, r)
	}
}

// index serves a project's simple-index page, in JSON when the client asks for
// it and in HTML otherwise.
func (h *pypiHandler) index(w http.ResponseWriter, r *http.Request, name string) {
	b, ok := h.lookup(name)
	if !ok {
		http.NotFound(w, r)
		return
	}
	base := baseURL(r)
	norm := NormalizePyPI(b.pkg.Name)
	type file struct {
		name, url, hash, uploaded string
	}
	var files []file
	var versions []string
	for _, v := range b.versions {
		hash := v.hash
		if b.pkg.BadHash {
			sum := sha256.Sum256([]byte("not the wheel"))
			hash = hex.EncodeToString(sum[:])
		}
		f := file{name: PyPIWheelName(b.pkg.Name, v.Version), hash: hash}
		f.url = fmt.Sprintf("%s/packages/%s/%s", base, norm, f.name)
		if !b.pkg.NoTime {
			f.uploaded = b.created.Add(-v.Age).Format(time.RFC3339Nano)
		}
		files = append(files, f)
		versions = append(versions, v.Version)
	}

	if strings.Contains(r.Header.Get("Accept"), "application/vnd.pypi.simple.v1+json") {
		var out []map[string]any
		for _, f := range files {
			entry := map[string]any{"filename": f.name, "url": f.url, "hashes": map[string]string{"sha256": f.hash}, "requires-python": ">=3.8", "yanked": false}
			if f.uploaded != "" {
				entry["upload-time"] = f.uploaded
			}
			out = append(out, entry)
		}
		writeJSONWithETagType(w, r, "application/vnd.pypi.simple.v1+json", map[string]any{
			"meta": map[string]string{"api-version": "1.1"}, "name": norm, "versions": versions, "files": out,
		})
		return
	}
	var page strings.Builder
	fmt.Fprintf(&page, "<!DOCTYPE html><html><head><meta name=\"pypi:repository-version\" content=\"1.0\"><title>Links for %s</title></head><body><h1>Links for %s</h1>\n", norm, norm)
	for _, f := range files {
		fmt.Fprintf(&page, "<a href=\"%s#sha256=%s\" data-requires-python=\"&gt;=3.8\">%s</a><br/>\n", html.EscapeString(f.url), f.hash, html.EscapeString(f.name))
	}
	page.WriteString("</body></html>\n")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(page.String()))
}

// provenance serves the integrity API's document for a file: nothing for most,
// and for a project that publishes a bad attestation, a bundle that cannot be
// verified.
func (h *pypiHandler) provenance(w http.ResponseWriter, r *http.Request, name, version, file string) {
	b, ok := h.lookup(name)
	if !ok || !b.pkg.BadAttestation || file != PyPIWheelName(b.pkg.Name, version) {
		http.NotFound(w, r)
		return
	}
	writeJSONWithETagType(w, r, "application/vnd.pypi.integrity.v1+json", map[string]any{
		"version": 1,
		"attestation_bundles": []map[string]any{{
			"publisher": map[string]string{"kind": "GitHub", "repository": "conformance/fixture"},
			"attestations": []map[string]any{{
				"version":               1,
				"verification_material": map[string]any{"certificate": "AAAA", "transparency_entries": []any{}},
				"envelope":              map[string]string{"statement": "AAAA", "signature": "AAAA"},
			}},
		}},
	})
}

func (h *pypiHandler) file(w http.ResponseWriter, r *http.Request, name, file string) {
	b, ok := h.lookup(name)
	if !ok {
		http.NotFound(w, r)
		return
	}
	for _, v := range b.versions {
		if file == PyPIWheelName(b.pkg.Name, v.Version) {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Length", fmt.Sprint(len(v.data)))
			_, _ = w.Write(v.data)
			return
		}
	}
	http.NotFound(w, r)
}

// buildPyPI instantiates tmpl as name (a tagged copy when tag is set).
func buildPyPI(tmpl PyPIPackage, name, tag string, all map[string]PyPIPackage) *builtPyPIPackage {
	p := tmpl
	p.Name = name
	b := &builtPyPIPackage{pkg: p, created: time.Now().UTC()}
	for _, v := range tmpl.versions() {
		if tag != "" && len(v.Deps) > 0 {
			deps := make(map[string]string, len(v.Deps))
			for dep, spec := range v.Deps {
				if _, ok := all[NormalizePyPI(dep)]; ok {
					dep += "-" + tag
				}
				deps[dep] = spec
			}
			v.Deps = deps
		}
		b.versions = append(b.versions, buildWheel(p, v))
	}
	return b
}

// writeJSONWithETagType is writeJSONWithETag for a document with its own
// media type.
func writeJSONWithETagType(w http.ResponseWriter, r *http.Request, contentType string, v any) {
	rec := &typeRecorder{ResponseWriter: w, contentType: contentType}
	writeJSONWithETag(rec, r, v)
}

// typeRecorder replaces the Content-Type writeJSONWithETag sets.
type typeRecorder struct {
	http.ResponseWriter
	contentType string
}

func (t *typeRecorder) WriteHeader(code int) {
	t.Header().Set("Content-Type", t.contentType)
	t.ResponseWriter.WriteHeader(code)
}

func (t *typeRecorder) Write(b []byte) (int, error) {
	t.Header().Set("Content-Type", t.contentType)
	return t.ResponseWriter.Write(b)
}

// wheelFiles are the files of a fixture wheel, by archive path.
func wheelFiles(p PyPIPackage, v PyPIVersion) (names []string, files map[string]string) {
	module := PyPIModule(p.Name)
	dist := module + "-" + v.Version + ".dist-info"
	var metadata strings.Builder
	fmt.Fprintf(&metadata, "Metadata-Version: 2.1\nName: %s\nVersion: %s\nRequires-Python: >=3.8\n", NormalizePyPI(p.Name), v.Version)
	deps := make([]string, 0, len(v.Deps))
	for dep := range v.Deps {
		deps = append(deps, dep)
	}
	sort.Strings(deps)
	for _, dep := range deps {
		fmt.Fprintf(&metadata, "Requires-Dist: %s%s\n", dep, v.Deps[dep])
	}
	files = map[string]string{
		module + "/__init__.py": "NAME = " + fmt.Sprintf("%q", p.Name) + "\n",
		module + "/MARKER":      PyPIMarker(p.Name, v.Version),
		dist + "/METADATA":      metadata.String(),
		dist + "/WHEEL":         "Wheel-Version: 1.0\nGenerator: conformance\nRoot-Is-Purelib: true\nTag: py3-none-any\n",
		dist + "/top_level.txt": module + "\n",
	}
	if p.Size > 0 {
		files[module+"/payload.bin"] = payload(p.Name, p.Size)
	}
	var record strings.Builder
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		sum := sha256.Sum256([]byte(files[name]))
		fmt.Fprintf(&record, "%s,sha256=%s,%d\n", name, base64.RawURLEncoding.EncodeToString(sum[:]), len(files[name]))
	}
	record.WriteString(dist + "/RECORD,,\n")
	files[dist+"/RECORD"] = record.String()
	names = append(names, dist+"/RECORD")
	return names, files
}

func buildWheel(p PyPIPackage, v PyPIVersion) builtWheel {
	names, files := wheelFiles(p, v)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range names {
		w, _ := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Unix(1577836800, 0)})
		_, _ = w.Write([]byte(files[name]))
	}
	_ = zw.Close()
	sum := sha256.Sum256(buf.Bytes())
	return builtWheel{PyPIVersion: v, data: buf.Bytes(), hash: hex.EncodeToString(sum[:])}
}
