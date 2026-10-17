package fixture

import (
	"archive/zip"
	"bytes"
	"crypto/sha512"
	"encoding/base64"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// NuGetVersion is one published version of a package.
type NuGetVersion struct {
	Version string
	// Deps are the packages this version depends on, by id, with a version
	// range.
	Deps map[string]string
	// Age is how long before the package was first served this version was
	// "published"; it becomes the registration's published time.
	Age time.Duration
}

// NuGetPackage is a deterministic package served by the NuGet fixture. A
// package with no Versions has the single version (Version, Deps, Age).
type NuGetPackage struct {
	ID       string
	Version  string
	Deps     map[string]string
	Age      time.Duration
	Versions []NuGetVersion
	// BadHash makes the catalog entry advertise a package hash that does not
	// match the .nupkg.
	BadHash bool
	// BadSignature puts a signature in the package that does not verify.
	BadSignature bool
	// NoTime leaves the published time out of the registration.
	NoTime bool
	// Size adds a deterministic incompressible payload of that many bytes.
	Size int
}

func (p NuGetPackage) versions() []NuGetVersion {
	if len(p.Versions) > 0 {
		return p.Versions
	}
	return []NuGetVersion{{Version: p.Version, Deps: p.Deps, Age: p.Age}}
}

// NuGetMarker is the content of MARKER in every fixture package; tests read it
// back from the restored package to prove the right bytes were installed.
func NuGetMarker(id, version string) string { return "conformance:" + id + "@" + version + "\n" }

// NuGetDefaultPackages is the standard package set the NuGet scenarios use.
// Every id can also be requested with a "-t<tag>" suffix, which yields an
// independent copy (dependencies carry the same suffix).
func NuGetDefaultPackages() []NuGetPackage {
	var lookalikes []NuGetPackage
	for _, id := range NuGetLookalikeNames() {
		lookalikes = append(lookalikes, NuGetPackage{ID: id, Version: "1.0.0", Age: aged})
	}
	return append(lookalikes, []NuGetPackage{
		{ID: "conf-simple", Version: "1.0.0", Age: aged},
		{ID: "conf-transitive", Version: "1.0.0", Age: aged, Deps: map[string]string{"conf-simple": "1.0.0"}},
		{ID: "conf-large", Version: "1.0.0", Age: aged, Size: 3 << 20},
		{ID: "conf-invalid-integrity", Version: "1.0.0", Age: aged, BadHash: true},
		{ID: "conf-bad-signature", Version: "1.0.0", Age: aged, BadSignature: true},
		{ID: "conf-fresh", Version: "1.0.0", Age: time.Hour},
		{ID: "conf-aged", Version: "1.0.0", Age: 3 * day},
		{ID: "conf-notime", Version: "1.0.0", NoTime: true},
		{ID: "conf-versions", Versions: []NuGetVersion{
			{Version: "1.0.0", Age: aged},
			{Version: "2.0.0", Age: time.Hour},
		}},
	}...)
}

// NuGetLookalikeNames are untagged package ids close to well-known packages,
// for the typosquat-detection scenarios. They are served as ordinary old
// packages. newtonsoft.jsno: one edit from newtonsoft.json (blocked).
// newtonsoftt.jsno: two edits, on a name long enough to allow two (warned).
// newtonsoft-ui: only shares a prefix (clean).
func NuGetLookalikeNames() []string {
	return []string{"newtonsoft.jsno", "newtonsoftt.jsno", "newtonsoft-ui"}
}

type builtNuGetVersion struct {
	NuGetVersion
	data []byte
	hash string
}

type builtNuGetPackage struct {
	pkg      NuGetPackage
	versions []builtNuGetVersion
	created  time.Time
}

// NuGet returns a handler speaking the NuGet v3 protocol for templates.
func NuGet(templates []NuGetPackage) http.Handler {
	byID := map[string]NuGetPackage{}
	for _, p := range templates {
		byID[strings.ToLower(p.ID)] = p
	}
	return &nugetHandler{templates: byID, built: map[string]*builtNuGetPackage{}}
}

type nugetHandler struct {
	templates map[string]NuGetPackage

	mu    sync.Mutex
	built map[string]*builtNuGetPackage
}

func (h *nugetHandler) lookup(id string) (*builtNuGetPackage, bool) {
	id = strings.ToLower(id)
	h.mu.Lock()
	defer h.mu.Unlock()
	if b, ok := h.built[id]; ok {
		return b, true
	}
	tmpl, tag, ok := h.template(id)
	if !ok {
		return nil, false
	}
	b := buildNuGet(tmpl, id, tag, h.templates)
	h.built[id] = b
	return b, true
}

func (h *nugetHandler) template(id string) (NuGetPackage, string, bool) {
	if t, ok := h.templates[id]; ok {
		return t, "", true
	}
	if m := tagSuffix.FindStringSubmatch(id); m != nil {
		if t, ok := h.templates[m[1]]; ok {
			return t, m[2], true
		}
	}
	return NuGetPackage{}, "", false
}

func (h *nugetHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	base := baseURL(r)
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch {
	case len(parts) == 2 && parts[0] == "v3" && parts[1] == "index.json":
		h.serviceIndex(w, r, base)
	case len(parts) == 3 && parts[0] == "v3" && parts[1] == "repository-signatures" && parts[2] == "index.json":
		h.repositorySignatures(w, r)
	case len(parts) >= 2 && parts[0] == "v3-flatcontainer":
		h.flat(w, r, parts[1:])
	case len(parts) == 4 && parts[0] == "v3" && parts[1] == "registration" && parts[3] == "index.json":
		h.registration(w, r, base, parts[2])
	case len(parts) == 4 && parts[0] == "v3" && parts[1] == "catalog" && strings.HasSuffix(parts[3], ".json"):
		h.catalog(w, r, base, parts[2], strings.TrimSuffix(parts[3], ".json"))
	default:
		http.NotFound(w, r)
	}
}

func (h *nugetHandler) serviceIndex(w http.ResponseWriter, r *http.Request, base string) {
	writeJSONWithETag(w, r, map[string]any{
		"version": "3.0.0",
		"resources": []map[string]string{
			{"@id": base + "/v3-flatcontainer/", "@type": "PackageBaseAddress/3.0.0"},
			{"@id": base + "/v3/registration/", "@type": "RegistrationsBaseUrl"},
			{"@id": base + "/v3/registration/", "@type": "RegistrationsBaseUrl/3.6.0"},
			{"@id": base + "/v3/repository-signatures/index.json", "@type": "RepositorySignatures/5.0.0"},
		},
	})
}

// repositorySignatures is the document naming the certificates the feed says it
// signs every package with. The fixture signs nothing, so a package it serves
// is one the feed claims to sign and does not.
func (h *nugetHandler) repositorySignatures(w http.ResponseWriter, r *http.Request) {
	writeJSONWithETag(w, r, map[string]any{
		"allRepositorySigned": true,
		"signingCertificates": []map[string]any{{
			"fingerprints": map[string]string{"2.16.840.1.101.3.4.2.1": strings.Repeat("ab", 32)},
			"subject":      "CN=conformance", "issuer": "CN=conformance",
			"notBefore": "2020-01-01T00:00:00Z", "notAfter": "2049-01-01T00:00:00Z",
			"contentUrl": "",
		}},
	})
}

// flat serves the flat container: <id>/index.json, <id>/<ver>/<id>.<ver>.nupkg
// and <id>/<ver>/<id>.nuspec.
func (h *nugetHandler) flat(w http.ResponseWriter, r *http.Request, rest []string) {
	b, ok := h.lookup(rest[0])
	if !ok {
		http.NotFound(w, r)
		return
	}
	lower := strings.ToLower(b.pkg.ID)
	if len(rest) == 2 && rest[1] == "index.json" {
		versions := []string{}
		for _, v := range b.versions {
			versions = append(versions, v.Version)
		}
		writeJSONWithETag(w, r, map[string]any{"versions": versions})
		return
	}
	if len(rest) != 3 {
		http.NotFound(w, r)
		return
	}
	for _, v := range b.versions {
		if v.Version != rest[1] {
			continue
		}
		switch rest[2] {
		case lower + "." + v.Version + ".nupkg":
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Length", fmt.Sprint(len(v.data)))
			_, _ = w.Write(v.data)
			return
		case lower + ".nuspec":
			w.Header().Set("Content-Type", "application/xml")
			_, _ = w.Write(nuspec(b.pkg.ID, v.NuGetVersion))
			return
		}
	}
	http.NotFound(w, r)
}

func (h *nugetHandler) registration(w http.ResponseWriter, r *http.Request, base, id string) {
	b, ok := h.lookup(id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	lower := strings.ToLower(b.pkg.ID)
	root := base + "/v3/registration/" + lower
	var leaves []map[string]any
	for _, v := range b.versions {
		entry := map[string]any{
			"@id":     fmt.Sprintf("%s/v3/catalog/%s/%s.json", base, lower, v.Version),
			"id":      b.pkg.ID,
			"version": v.Version,
			"listed":  true,
		}
		if !b.pkg.NoTime {
			entry["published"] = b.created.Add(-v.Age).Format(time.RFC3339Nano)
		}
		leaves = append(leaves, map[string]any{
			"@id":            fmt.Sprintf("%s/%s.json", root, v.Version),
			"@type":          "Package",
			"catalogEntry":   entry,
			"packageContent": fmt.Sprintf("%s/v3-flatcontainer/%s/%s/%s.%s.nupkg", base, lower, v.Version, lower, v.Version),
			"registration":   root + "/index.json",
		})
	}
	first, last := b.versions[0].Version, b.versions[len(b.versions)-1].Version
	writeJSONWithETag(w, r, map[string]any{
		"@id":   root + "/index.json",
		"count": 1,
		"items": []map[string]any{{
			"@id": root + "/page/" + first + "/" + last + ".json", "@type": "catalog:CatalogPage",
			"count": len(leaves), "lower": first, "upper": last, "parent": root + "/index.json", "items": leaves,
		}},
	})
}

// catalog serves a version's catalog entry, which is where the package hash is.
func (h *nugetHandler) catalog(w http.ResponseWriter, r *http.Request, base, id, version string) {
	b, ok := h.lookup(id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	for _, v := range b.versions {
		if v.Version != version {
			continue
		}
		hash := v.hash
		if b.pkg.BadHash {
			sum := sha512.Sum512([]byte("not the package"))
			hash = base64.StdEncoding.EncodeToString(sum[:])
		}
		writeJSONWithETag(w, r, map[string]any{
			"@id": fmt.Sprintf("%s/v3/catalog/%s/%s.json", base, strings.ToLower(b.pkg.ID), v.Version), "id": b.pkg.ID, "version": v.Version,
			"packageHash": hash, "packageHashAlgorithm": "SHA512",
		})
		return
	}
	http.NotFound(w, r)
}

// buildNuGet instantiates tmpl as id (a tagged copy when tag is set).
func buildNuGet(tmpl NuGetPackage, id, tag string, all map[string]NuGetPackage) *builtNuGetPackage {
	p := tmpl
	p.ID = id
	b := &builtNuGetPackage{pkg: p, created: time.Now().UTC()}
	for _, v := range tmpl.versions() {
		if tag != "" && len(v.Deps) > 0 {
			deps := make(map[string]string, len(v.Deps))
			for dep, rng := range v.Deps {
				if _, ok := all[strings.ToLower(dep)]; ok {
					dep += "-" + tag
				}
				deps[dep] = rng
			}
			v.Deps = deps
		}
		b.versions = append(b.versions, buildNuPkg(p, v))
	}
	return b
}

func nuspec(id string, v NuGetVersion) []byte {
	var sb strings.Builder
	fmt.Fprintf(&sb, `<?xml version="1.0"?>
<package xmlns="http://schemas.microsoft.com/packaging/2013/05/nuspec.xsd"><metadata><id>%s</id><version>%s</version><authors>conformance</authors><description>conformance fixture</description>`, id, v.Version)
	if len(v.Deps) > 0 {
		sb.WriteString(`<dependencies><group targetFramework="net8.0">`)
		deps := make([]string, 0, len(v.Deps))
		for dep := range v.Deps {
			deps = append(deps, dep)
		}
		sort.Strings(deps)
		for _, dep := range deps {
			fmt.Fprintf(&sb, `<dependency id="%s" version="%s" />`, dep, v.Deps[dep])
		}
		sb.WriteString(`</group></dependencies>`)
	}
	sb.WriteString(`</metadata></package>` + "\n")
	return []byte(sb.String())
}

func buildNuPkg(p NuGetPackage, v NuGetVersion) builtNuGetVersion {
	files := []struct{ name, content string }{
		{p.ID + ".nuspec", string(nuspec(p.ID, v))},
		{"lib/net8.0/_._", ""},
		{"MARKER", NuGetMarker(p.ID, v.Version)},
	}
	if p.Size > 0 {
		files = append(files, struct{ name, content string }{"content/payload.bin", payload(p.ID, p.Size)})
	}
	if p.BadSignature {
		files = append(files, struct{ name, content string }{".signature.p7s", "not a CMS signature"})
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		w, _ := zw.CreateHeader(&zip.FileHeader{Name: f.name, Method: zip.Deflate, Modified: time.Unix(1577836800, 0)})
		_, _ = w.Write([]byte(f.content))
	}
	_ = zw.Close()
	sum := sha512.Sum512(buf.Bytes())
	return builtNuGetVersion{NuGetVersion: v, data: buf.Bytes(), hash: base64.StdEncoding.EncodeToString(sum[:])}
}
