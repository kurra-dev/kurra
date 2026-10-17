package fixture

import (
	"archive/zip"
	"bytes"
	"crypto/sha1" //nolint:gosec // Composer's dist.shasum is a SHA-1
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// ComposerVersion is one published version of a package.
type ComposerVersion struct {
	Version string
	// Require are the packages this version requires, with a constraint.
	Require map[string]string
	// Age is how long before the package was first served this version was
	// "published"; it becomes the entry's time.
	Age time.Duration
}

// ComposerPackage is a deterministic package served by the Composer fixture. A
// package with no Versions has the single version (Version, Require, Age).
// Names are "vendor/name".
type ComposerPackage struct {
	Name     string
	Version  string
	Require  map[string]string
	Age      time.Duration
	Versions []ComposerVersion
	// BadShasum makes the metadata advertise a dist.shasum that does not match
	// the archive.
	BadShasum bool
	// NoTime leaves the time out of the metadata.
	NoTime bool
	// Size adds a deterministic incompressible payload of that many bytes.
	Size int
}

func (p ComposerPackage) versions() []ComposerVersion {
	if len(p.Versions) > 0 {
		return p.Versions
	}
	return []ComposerVersion{{Version: p.Version, Require: p.Require, Age: p.Age}}
}

// ComposerMarker is the content of src/MARKER in every fixture archive; tests
// read it back from vendor/ to prove the right bytes were installed.
func ComposerMarker(name, version string) string { return "conformance:" + name + "@" + version }

// ComposerDefaultPackages is the standard package set the Composer scenarios
// use. Every name can also be requested with a "-t<tag>" suffix on its vendor,
// which yields an independent copy (requirements carry the same suffix).
func ComposerDefaultPackages() []ComposerPackage {
	var lookalikes []ComposerPackage
	for _, name := range ComposerLookalikeNames() {
		lookalikes = append(lookalikes, ComposerPackage{Name: name, Version: "1.0.0", Age: aged})
	}
	return append(lookalikes, []ComposerPackage{
		{Name: "conf/simple", Version: "1.0.0", Age: aged},
		{Name: "conf/transitive", Version: "1.0.0", Age: aged, Require: map[string]string{"conf/simple": "^1.0"}},
		// Under a vendor of its own: a reservation covers a whole vendor, and the
		// reservation scenarios need a package it leaves alone.
		{Name: "conf-b/large", Version: "1.0.0", Age: aged, Size: 3 << 20},
		{Name: "conf/invalid-integrity", Version: "1.0.0", Age: aged, BadShasum: true},
		{Name: "conf/fresh", Version: "1.0.0", Age: time.Hour},
		{Name: "conf/aged", Version: "1.0.0", Age: 3 * day},
		{Name: "conf/notime", Version: "1.0.0", NoTime: true},
		{Name: "conf/versions", Versions: []ComposerVersion{
			{Version: "1.0.0", Age: aged},
			{Version: "2.0.0", Age: time.Hour},
		}},
	}...)
}

// ComposerLookalikeNames are untagged package names close to well-known
// packages, for the typosquat-detection scenarios. They are served as ordinary
// old packages.
func ComposerLookalikeNames() []string {
	return []string{"symfony/consol", "symfonyy/consol", "symfony/console-ui"}
}

type builtComposerVersion struct {
	ComposerVersion
	data   []byte
	shasum string
}

type builtComposerPackage struct {
	pkg      ComposerPackage
	versions []builtComposerVersion
	created  time.Time
}

// Composer returns a handler speaking the Composer v2 repository protocol for
// templates.
func Composer(templates []ComposerPackage) http.Handler {
	byName := map[string]ComposerPackage{}
	for _, p := range templates {
		byName[p.Name] = p
	}
	return &composerHandler{templates: byName, built: map[string]*builtComposerPackage{}}
}

type composerHandler struct {
	templates map[string]ComposerPackage
	licenses  func() map[string]string

	mu    sync.Mutex
	built map[string]*builtComposerPackage
}

// bindConfig lets the handler declare the licenses a scenario sets.
func (h *composerHandler) bindConfig(get func() Config) {
	h.licenses = func() map[string]string { return get().Licenses }
}

func (h *composerHandler) lookup(name string) (*builtComposerPackage, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if b, ok := h.built[name]; ok {
		return b, true
	}
	tmpl, tag, ok := h.template(name)
	if !ok {
		return nil, false
	}
	b := buildComposer(tmpl, name, tag, h.templates)
	h.built[name] = b
	return b, true
}

func (h *composerHandler) template(name string) (ComposerPackage, string, bool) {
	if t, ok := h.templates[name]; ok {
		return t, "", true
	}
	// A copy carries its tag on the vendor, which is what a reservation covers.
	if vendor, pkg, ok := strings.Cut(name, "/"); ok {
		if m := tagSuffix.FindStringSubmatch(vendor); m != nil {
			if t, ok := h.templates[m[1]+"/"+pkg]; ok {
				return t, m[2], true
			}
		}
	}
	return ComposerPackage{}, "", false
}

// ComposerReference is the dist reference the fixture gives a version.
func ComposerReference(name, version string) string {
	sum := sha1.Sum([]byte(name + "@" + version)) //nolint:gosec // a commit-hash-shaped identifier
	return hex.EncodeToString(sum[:])
}

func (h *composerHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	path := strings.Trim(r.URL.Path, "/")
	switch {
	case path == "packages.json":
		writeJSONWithETag(w, r, map[string]any{"metadata-url": "/p2/%package%.json"})
	case strings.HasPrefix(path, "p2/") && strings.HasSuffix(path, ".json"):
		h.metadata(w, r, strings.TrimSuffix(strings.TrimPrefix(path, "p2/"), ".json"))
	case strings.HasPrefix(path, "zip/") && strings.HasSuffix(path, ".zip"):
		h.archive(w, r, strings.TrimSuffix(strings.TrimPrefix(path, "zip/"), ".zip"))
	default:
		http.NotFound(w, r)
	}
}

// metadata serves a package's versions. The ~dev document of a package is
// never there.
func (h *composerHandler) metadata(w http.ResponseWriter, r *http.Request, name string) {
	b, ok := h.lookup(name)
	if !ok {
		http.NotFound(w, r)
		return
	}
	base := baseURL(r)
	var entries []map[string]any
	for _, v := range b.versions {
		shasum := v.shasum
		if b.pkg.BadShasum {
			sum := sha1.Sum([]byte("not the archive")) //nolint:gosec // see above
			shasum = hex.EncodeToString(sum[:])
		}
		entry := map[string]any{
			"name": b.pkg.Name, "version": v.Version, "version_normalized": v.Version + ".0",
			"dist": map[string]string{
				"type": "zip", "url": fmt.Sprintf("%s/zip/%s/%s.zip", base, b.pkg.Name, v.Version),
				"reference": ComposerReference(b.pkg.Name, v.Version), "shasum": shasum,
			},
		}
		if len(v.Require) > 0 {
			entry["require"] = v.Require
		}
		if !b.pkg.NoTime {
			entry["time"] = b.created.Add(-v.Age).Format("2006-01-02T15:04:05+00:00")
		}
		if h.licenses != nil {
			if license, ok := h.licenses()[b.pkg.Name]; ok {
				entry["license"] = []string{license}
			}
		}
		entries = append(entries, entry)
	}
	writeJSONWithETag(w, r, map[string]any{"minified": "composer/2.0", "packages": map[string]any{b.pkg.Name: entries}})
}

func (h *composerHandler) archive(w http.ResponseWriter, r *http.Request, rest string) {
	i := strings.LastIndex(rest, "/")
	if i <= 0 {
		http.NotFound(w, r)
		return
	}
	b, ok := h.lookup(rest[:i])
	if !ok {
		http.NotFound(w, r)
		return
	}
	for _, v := range b.versions {
		if v.Version == rest[i+1:] {
			w.Header().Set("Content-Type", "application/zip")
			w.Header().Set("Content-Length", fmt.Sprint(len(v.data)))
			_, _ = w.Write(v.data)
			return
		}
	}
	http.NotFound(w, r)
}

// buildComposer instantiates tmpl as name (a tagged copy when tag is set).
func buildComposer(tmpl ComposerPackage, name, tag string, all map[string]ComposerPackage) *builtComposerPackage {
	p := tmpl
	p.Name = name
	b := &builtComposerPackage{pkg: p, created: time.Now().UTC()}
	for _, v := range tmpl.versions() {
		if tag != "" && len(v.Require) > 0 {
			req := make(map[string]string, len(v.Require))
			for dep, constraint := range v.Require {
				if _, ok := all[dep]; ok {
					vendor, pkg, _ := strings.Cut(dep, "/")
					dep = vendor + "-" + tag + "/" + pkg
				}
				req[dep] = constraint
			}
			v.Require = req
		}
		b.versions = append(b.versions, buildComposerArchive(p, v))
	}
	return b
}

func buildComposerArchive(p ComposerPackage, v ComposerVersion) builtComposerVersion {
	manifest := fmt.Sprintf("{\"name\":%q,\"description\":\"conformance fixture\",\"version\":%q}\n", p.Name, v.Version)
	files := []struct{ name, content string }{
		{"composer.json", manifest},
		{"src/MARKER", ComposerMarker(p.Name, v.Version)},
	}
	if p.Size > 0 {
		files = append(files, struct{ name, content string }{"src/payload.bin", payload(p.Name, p.Size)})
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		w, _ := zw.CreateHeader(&zip.FileHeader{Name: f.name, Method: zip.Deflate, Modified: time.Unix(1577836800, 0)})
		_, _ = w.Write([]byte(f.content))
	}
	_ = zw.Close()
	sum := sha1.Sum(buf.Bytes()) //nolint:gosec // see above
	return builtComposerVersion{ComposerVersion: v, data: buf.Bytes(), shasum: hex.EncodeToString(sum[:])}
}
