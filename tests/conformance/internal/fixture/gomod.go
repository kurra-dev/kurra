package fixture

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// GoVersion is one tagged version of a module.
type GoVersion struct {
	Version string
	// Age is how long before the module was first served this version was
	// "committed"; it is the Time of the version's .info.
	Age time.Duration
}

// GoModule is a deterministic module served by the Go fixture. A module with
// no Versions has the single version (Version, Age). Paths are
// "example.com/<group>/<name>".
type GoModule struct {
	Path     string
	Version  string
	Age      time.Duration
	Versions []GoVersion
	// Requires are modules (by template path) every version requires, at
	// v1.0.0.
	Requires []string
	// NoTime leaves the Time out of .info.
	NoTime bool
	// Size adds a deterministic payload of that many bytes to the zip.
	Size int
}

func (m GoModule) versions() []GoVersion {
	if len(m.Versions) > 0 {
		return m.Versions
	}
	return []GoVersion{{Version: m.Version, Age: m.Age}}
}

// GoMarker is the content of the Marker constant in every fixture zip; tests
// read it back from the module cache to prove the right bytes were installed.
func GoMarker(path, version string) string { return "conformance:" + path + "@" + version }

// GoDefaultModules is the standard module set the Go scenarios use. A copy
// whose group carries a "-t<tag>" suffix ("example.com/conf-t4/simple") is
// independent of every other copy.
func GoDefaultModules() []GoModule {
	var lookalikes []GoModule
	for _, p := range GoLookalikePaths() {
		lookalikes = append(lookalikes, GoModule{Path: p, Version: "v1.0.0", Age: aged})
	}
	return append(lookalikes, []GoModule{
		{Path: "example.com/conf/simple", Version: "v1.0.0", Age: aged},
		{Path: "example.com/conf/transitive", Version: "v1.0.0", Age: aged, Requires: []string{"example.com/conf/simple"}},
		// Under a group of its own: a reservation covers a whole prefix, and
		// the reservation scenarios need a module it leaves alone.
		{Path: "example.com/conf-b/large", Version: "v1.0.0", Age: aged, Size: 3 << 20},
		{Path: "example.com/conf/fresh", Version: "v1.0.0", Age: time.Hour},
		{Path: "example.com/conf/aged", Version: "v1.0.0", Age: 3 * day},
		{Path: "example.com/conf/notime", Version: "v1.0.0", NoTime: true},
		{Path: "example.com/conf/versions", Versions: []GoVersion{
			{Version: "v1.0.0", Age: aged},
			{Version: "v1.1.0", Age: time.Hour},
		}},
	}...)
}

// GoLookalikePaths are untagged module paths close to well-known modules, for
// the typosquat-detection scenarios. They are served as ordinary old modules.
func GoLookalikePaths() []string {
	return []string{"github.com/gin-gonnic/gin", "github.com/gin-gonnicc/gin", "github.com/gin-gonic/gin-ui"}
}

type builtGoVersion struct {
	GoVersion
	mod  []byte
	zip  []byte
	time time.Time
}

type builtGoModule struct {
	module   GoModule
	versions []builtGoVersion
}

// GoMod returns a handler speaking the GOPROXY protocol for templates.
func GoMod(templates []GoModule) http.Handler {
	byPath := map[string]GoModule{}
	for _, m := range templates {
		byPath[m.Path] = m
	}
	return &goHandler{templates: byPath, built: map[string]*builtGoModule{}}
}

type goHandler struct {
	templates map[string]GoModule

	mu    sync.Mutex
	built map[string]*builtGoModule
}

func (h *goHandler) lookup(path string) (*builtGoModule, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if b, ok := h.built[path]; ok {
		return b, true
	}
	tmpl, tag, ok := h.template(path)
	if !ok {
		return nil, false
	}
	b := buildGoModule(tmpl, path, tag, h.templates)
	h.built[path] = b
	return b, true
}

// template finds the template a path is a copy of: the path itself, or one
// whose group carries a scenario tag.
func (h *goHandler) template(path string) (GoModule, string, bool) {
	if t, ok := h.templates[path]; ok {
		return t, "", true
	}
	parts := strings.SplitN(path, "/", 3)
	if len(parts) == 3 {
		if m := tagSuffix.FindStringSubmatch(parts[1]); m != nil {
			if t, ok := h.templates[parts[0]+"/"+m[1]+"/"+parts[2]]; ok {
				return t, m[2], true
			}
		}
	}
	return GoModule{}, "", false
}

// tagged is the path of a template's copy for a tag.
func goTagged(path, tag string) string {
	parts := strings.SplitN(path, "/", 3)
	if tag == "" || len(parts) != 3 {
		return path
	}
	return parts[0] + "/" + parts[1] + "-" + tag + "/" + parts[2]
}

func (h *goHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/")
	switch {
	case strings.HasSuffix(path, "/@latest"):
		h.latest(w, r, strings.TrimSuffix(path, "/@latest"))
	case strings.Contains(path, "/@v/"):
		mod, file, _ := strings.Cut(path, "/@v/")
		h.versionFile(w, r, mod, file)
	default:
		http.NotFound(w, r)
	}
}

func (h *goHandler) latest(w http.ResponseWriter, r *http.Request, path string) {
	b, ok := h.lookup(path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, goInfo(b.module, b.versions[len(b.versions)-1]))
}

func (h *goHandler) versionFile(w http.ResponseWriter, r *http.Request, path, file string) {
	b, ok := h.lookup(path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if file == "list" {
		var out strings.Builder
		for _, v := range b.versions {
			out.WriteString(v.Version + "\n")
		}
		body := []byte(out.String())
		sum := sha256.Sum256(body)
		etag := `"` + hex.EncodeToString(sum[:8]) + `"`
		w.Header().Set("ETag", etag)
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write(body)
		return
	}
	dot := strings.LastIndex(file, ".")
	if dot <= 0 {
		http.NotFound(w, r)
		return
	}
	version, ext := file[:dot], file[dot+1:]
	for _, v := range b.versions {
		if v.Version != version {
			continue
		}
		switch ext {
		case "info":
			writeJSON(w, goInfo(b.module, v))
		case "mod":
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = w.Write(v.mod)
		case "zip":
			w.Header().Set("Content-Type", "application/zip")
			w.Header().Set("Content-Length", fmt.Sprint(len(v.zip)))
			_, _ = w.Write(v.zip)
		default:
			http.NotFound(w, r)
		}
		return
	}
	http.NotFound(w, r)
}

func goInfo(m GoModule, v builtGoVersion) map[string]any {
	info := map[string]any{"Version": v.Version}
	if !m.NoTime {
		info["Time"] = v.time.Format(time.RFC3339)
	}
	return info
}

// buildGoModule instantiates tmpl as path (a tagged copy when tag is set).
func buildGoModule(tmpl GoModule, path, tag string, all map[string]GoModule) *builtGoModule {
	m := tmpl
	m.Path = path
	b := &builtGoModule{module: m}
	created := time.Now().UTC()
	vs := m.versions()
	sort.SliceStable(vs, func(i, j int) bool { return vs[i].Version < vs[j].Version })
	for _, v := range vs {
		var requires []string
		for _, dep := range tmpl.Requires {
			if _, ok := all[dep]; ok {
				dep = goTagged(dep, tag)
			}
			requires = append(requires, dep)
		}
		mod := goModFile(path, requires)
		b.versions = append(b.versions, builtGoVersion{GoVersion: v, mod: mod, zip: goZip(m, v.Version, mod), time: created.Add(-v.Age)})
	}
	return b
}

func goModFile(path string, requires []string) []byte {
	var out bytes.Buffer
	// Before go 1.17 a module's requirements are not pruned from the graph,
	// so a dependency's files are fetched whoever asks for them.
	fmt.Fprintf(&out, "module %s\n\ngo 1.16\n", path)
	for _, dep := range requires {
		fmt.Fprintf(&out, "\nrequire %s v1.0.0\n", dep)
	}
	return out.Bytes()
}

func goZip(m GoModule, version string, mod []byte) []byte {
	prefix := m.Path + "@" + version + "/"
	files := []struct{ name, content string }{
		{"go.mod", string(mod)},
		{"marker.go", fmt.Sprintf("package conf\n\n// Marker identifies the fixture bytes.\nconst Marker = %q\n", GoMarker(m.Path, version))},
	}
	if m.Size > 0 {
		files = append(files, struct{ name, content string }{"payload.dat", payload(m.Path, m.Size)})
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		w, _ := zw.CreateHeader(&zip.FileHeader{Name: prefix + f.name, Method: zip.Deflate, Modified: time.Unix(1577836800, 0)})
		_, _ = w.Write([]byte(f.content))
	}
	_ = zw.Close()
	return buf.Bytes()
}
