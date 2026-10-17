package fixture

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// CargoVersion is one published version of a crate.
type CargoVersion struct {
	Version string
	Deps    map[string]string
	// Age is how long before the crate was first served this version was
	// "published"; it becomes the index line's pubtime.
	Age time.Duration
}

// CargoPackage is a deterministic crate served by the Cargo fixture. A crate
// with no Versions has the single version (Version, Deps, Age).
type CargoPackage struct {
	Name     string
	Version  string
	Deps     map[string]string
	Age      time.Duration
	Versions []CargoVersion
	// BadChecksum makes the index advertise a cksum that does not match the
	// .crate.
	BadChecksum bool
	// NoTime omits pubtime, so no release date is known.
	NoTime bool
	// Size adds a deterministic incompressible payload of that many bytes.
	Size int
}

func (p CargoPackage) versions() []CargoVersion {
	if len(p.Versions) > 0 {
		return p.Versions
	}
	return []CargoVersion{{Version: p.Version, Deps: p.Deps, Age: p.Age}}
}

// CargoMarker is the content of MARKER in every fixture crate; tests read it
// back from the unpacked source to prove the right bytes were built.
func CargoMarker(name, version string) string { return "conformance:" + name + "@" + version + "\n" }

// CargoDefaultPackages is the standard crate set the Cargo scenarios use.
// Every name can also be requested with a "-t<tag>" suffix, which yields an
// independent copy (dependencies carry the same suffix).
func CargoDefaultPackages() []CargoPackage {
	var lookalikes []CargoPackage
	for _, name := range CargoLookalikeNames() {
		lookalikes = append(lookalikes, CargoPackage{Name: name, Version: "1.0.0", Age: aged})
	}
	return append(lookalikes, []CargoPackage{
		{Name: "conf-simple", Version: "1.0.0", Age: aged},
		{Name: "conf-transitive", Version: "1.0.0", Age: aged, Deps: map[string]string{"conf-simple": "^1.0.0"}},
		{Name: "conf-large", Version: "1.0.0", Age: aged, Size: 3 << 20},
		{Name: "conf-invalid-integrity", Version: "1.0.0", Age: aged, BadChecksum: true},
		{Name: "conf-fresh", Version: "1.0.0", Age: time.Hour},
		{Name: "conf-aged", Version: "1.0.0", Age: 3 * day},
		{Name: "conf-notime", Version: "1.0.0", NoTime: true},
		{Name: "conf-versions", Versions: []CargoVersion{
			{Version: "1.0.0", Age: aged},
			{Version: "2.0.0", Age: time.Hour},
		}},
	}...)
}

// CargoLookalikeNames are untagged crate names close to well-known crates,
// for the typosquat-detection scenarios. They are served as ordinary old
// crates. tokioo: one edit from tokio (blocked). serdee_jsno: two edits from
// serde_json, a name long enough to allow two (warned). serde-ui: only shares
// a prefix with serde (clean).
func CargoLookalikeNames() []string {
	return []string{"tokioo", "serdee_jsno", "serde-ui"}
}

// downloadPrefix is where the fixture serves .crate files, the path kurra
// serves them under as well.
const downloadPrefix = "api/v1/crates"

type builtCrate struct {
	CargoVersion
	data  []byte
	cksum string
}

type builtCargoPackage struct {
	pkg      CargoPackage
	versions []builtCrate
	created  time.Time
}

// Cargo returns a handler speaking the sparse registry protocol for
// templates.
func Cargo(templates []CargoPackage) http.Handler {
	byName := map[string]CargoPackage{}
	for _, p := range templates {
		byName[p.Name] = p
	}
	return &cargoHandler{templates: byName, built: map[string]*builtCargoPackage{}}
}

type cargoHandler struct {
	templates map[string]CargoPackage

	mu    sync.Mutex
	built map[string]*builtCargoPackage
}

func (h *cargoHandler) lookup(name string) (*builtCargoPackage, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if b, ok := h.built[name]; ok {
		return b, true
	}
	tmpl, tag, ok := h.template(name)
	if !ok {
		return nil, false
	}
	b := buildCargo(tmpl, name, tag, h.templates)
	h.built[name] = b
	return b, true
}

func (h *cargoHandler) template(name string) (CargoPackage, string, bool) {
	if t, ok := h.templates[name]; ok {
		return t, "", true
	}
	if m := tagSuffix.FindStringSubmatch(name); m != nil {
		if t, ok := h.templates[m[1]]; ok {
			return t, m[2], true
		}
	}
	return CargoPackage{}, "", false
}

func (h *cargoHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/")
	switch {
	case path == "config.json":
		base := "http://" + r.Host
		if r.TLS != nil {
			base = "https://" + r.Host
		}
		writeJSON(w, map[string]string{"dl": base + "/" + downloadPrefix, "api": base})
	case strings.HasPrefix(path, downloadPrefix+"/"):
		h.download(w, strings.TrimPrefix(path, downloadPrefix+"/"))
	default:
		h.index(w, r, path)
	}
}

// index serves the crate's index file, one JSON line per version.
func (h *cargoHandler) index(w http.ResponseWriter, r *http.Request, path string) {
	name := path[strings.LastIndex(path, "/")+1:]
	b, ok := h.lookup(name)
	if !ok || path != CargoIndexPath(name) {
		http.NotFound(w, r)
		return
	}
	var body bytes.Buffer
	for _, v := range b.versions {
		cksum := v.cksum
		if b.pkg.BadChecksum {
			sum := sha256.Sum256([]byte("not the crate"))
			cksum = hex.EncodeToString(sum[:])
		}
		deps := []map[string]any{}
		for _, dep := range sortedKeys(v.Deps) {
			deps = append(deps, map[string]any{
				"name": dep, "req": v.Deps[dep], "features": []string{},
				"optional": false, "default_features": true, "target": nil, "kind": "normal",
			})
		}
		line := map[string]any{
			"name": b.pkg.Name, "vers": v.Version, "deps": deps, "cksum": cksum,
			"features": map[string][]string{}, "yanked": false, "links": nil, "v": 2,
		}
		if !b.pkg.NoTime {
			line["pubtime"] = b.created.Add(-v.Age).Format(time.RFC3339)
		}
		enc, _ := json.Marshal(line)
		body.Write(enc)
		body.WriteByte('\n')
	}
	sum := sha256.Sum256(body.Bytes())
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	_, _ = w.Write(body.Bytes())
}

// download serves "<crate>/<version>/download".
func (h *cargoHandler) download(w http.ResponseWriter, rest string) {
	parts := strings.Split(rest, "/")
	if len(parts) != 3 || parts[2] != "download" {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	b, ok := h.lookup(parts[0])
	if !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	for _, v := range b.versions {
		if v.Version == parts[1] {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Length", fmt.Sprint(len(v.data)))
			_, _ = w.Write(v.data)
			return
		}
	}
	http.Error(w, "not found", http.StatusNotFound)
}

// CargoIndexPath is where a crate's index file lives in a sparse index.
func CargoIndexPath(name string) string {
	name = strings.ToLower(name)
	switch len(name) {
	case 1:
		return "1/" + name
	case 2:
		return "2/" + name
	case 3:
		return "3/" + name[:1] + "/" + name
	}
	return name[:2] + "/" + name[2:4] + "/" + name
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// buildCargo instantiates tmpl as name (a tagged copy when tag is set).
func buildCargo(tmpl CargoPackage, name, tag string, all map[string]CargoPackage) *builtCargoPackage {
	p := tmpl
	p.Name = name
	b := &builtCargoPackage{pkg: p, created: time.Now().UTC()}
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
		b.versions = append(b.versions, buildCrate(p, v))
	}
	return b
}

func buildCrate(p CargoPackage, v CargoVersion) builtCrate {
	var manifest strings.Builder
	fmt.Fprintf(&manifest, "[package]\nname = %q\nversion = %q\nedition = \"2021\"\n", p.Name, v.Version)
	for _, dep := range sortedKeys(v.Deps) {
		fmt.Fprintf(&manifest, "\n[dependencies.%s]\nversion = %q\n", dep, v.Deps[dep])
	}
	files := map[string]string{
		"Cargo.toml": manifest.String(),
		"MARKER":     CargoMarker(p.Name, v.Version),
		"src/lib.rs": "pub fn marker() {}\n",
	}
	if p.Size > 0 {
		files["payload.bin"] = payload(p.Name, p.Size)
	}

	root := p.Name + "-" + v.Version + "/"
	var buf bytes.Buffer
	gz, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	tw := tar.NewWriter(gz)
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		_ = tw.WriteHeader(&tar.Header{Name: root + n, Mode: 0o644, Size: int64(len(files[n])), ModTime: time.Unix(0, 0)})
		_, _ = tw.Write([]byte(files[n]))
	}
	_ = tw.Close()
	_ = gz.Close()

	sum := sha256.Sum256(buf.Bytes())
	return builtCrate{CargoVersion: v, data: buf.Bytes(), cksum: hex.EncodeToString(sum[:])}
}
