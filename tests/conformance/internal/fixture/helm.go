package fixture

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp/clearsign"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
)

// HelmSignature says whether a chart has a provenance file and how it holds up.
type HelmSignature string

const (
	// HelmUnsigned publishes no .prov.
	HelmUnsigned HelmSignature = ""
	// HelmSigned publishes a .prov signed by the key the registry is given,
	// stating the chart's digest.
	HelmSigned HelmSignature = "signed"
	// HelmBadSignature publishes a .prov signed by that key that states the
	// digest of other bytes than the chart's.
	HelmBadSignature HelmSignature = "badsig"
)

// HelmPublicKey is the armored public key a signed chart verifies against: the
// same key the apt fixture signs with.
func HelmPublicKey() string { return APTPublicKey() }

// HelmVersion is one published version of a chart.
type HelmVersion struct {
	Version string
	// Age is how long before the repository was first served this version was
	// "created"; it is the entry's created time.
	Age time.Duration
}

// HelmChart is a deterministic chart served by the Helm fixture, a classic
// chart repository. A chart with no Versions has the single version
// (Version, Age).
type HelmChart struct {
	Name     string
	Version  string
	Age      time.Duration
	Versions []HelmVersion
	// BadDigest makes the index list a digest other than the archive's.
	BadDigest bool
	// NoDigest leaves the digest out of the index entry.
	NoDigest bool
	// NoCreated leaves the created time out of the index entry.
	NoCreated bool
	// Size adds a deterministic payload of that many bytes to the archive.
	Size int
	// NoArchive lists the chart in the index and serves no archive for it.
	NoArchive bool
	// Sig is the chart's provenance file.
	Sig HelmSignature
}

func (c HelmChart) versions() []HelmVersion {
	if len(c.Versions) > 0 {
		return c.Versions
	}
	return []HelmVersion{{Version: c.Version, Age: c.Age}}
}

// HelmMarker is the description in every fixture chart's Chart.yaml; tests
// read it back from the pulled chart to prove the right bytes were fetched.
func HelmMarker(name, version string) string { return "conformance:" + name + "@" + version }

// HelmDefaultCharts is the standard chart set the Helm scenarios use. A chart
// whose name ends in "-t<tag>" is an independent copy of the template.
func HelmDefaultCharts() []HelmChart {
	var lookalikes []HelmChart
	for _, name := range HelmLookalikes() {
		lookalikes = append(lookalikes, HelmChart{Name: name, Version: "1.0.0", Age: aged})
	}
	return append(lookalikes, []HelmChart{
		{Name: "conf-simple", Version: "1.0.0", Age: aged},
		{Name: "conf-signed", Version: "1.0.0", Age: aged, Sig: HelmSigned},
		{Name: "conf-badsig", Version: "1.0.0", Age: aged, Sig: HelmBadSignature},
		{Name: "conf-large", Version: "1.0.0", Age: aged, Size: 3 << 20},
		{Name: "conf-invalid-integrity", Version: "1.0.0", Age: aged, BadDigest: true},
		{Name: "conf-fresh", Version: "1.0.0", Age: time.Hour},
		{Name: "conf-aged", Version: "1.0.0", Age: 3 * day},
		{Name: "conf-notime", Version: "1.0.0", NoCreated: true},
		{Name: "conf-missing", Version: "1.0.0", Age: aged, NoArchive: true},
		{Name: "conf-versions", Versions: []HelmVersion{
			{Version: "1.0.0", Age: aged},
			{Version: "2.0.0", Age: time.Hour},
		}},
	}...)
}

// HelmLookalikes are untagged chart names close to well-known charts, for the
// typosquat-detection scenarios.
func HelmLookalikes() []string {
	return []string{"ingress-nginxx", "ingress-nginxxx", "ingress-nginx-ui"}
}

type builtHelmChart struct {
	chart    HelmChart
	versions []builtHelmVersion
}

type builtHelmVersion struct {
	HelmVersion
	archive []byte
	digest  string
	created time.Time
}

// Helm returns a handler serving a classic chart repository of templates.
func Helm(templates []HelmChart) http.Handler {
	byName := map[string]HelmChart{}
	for _, c := range templates {
		byName[c.Name] = c
	}
	return &helmHandler{templates: byName, built: map[string]*builtHelmChart{}}
}

type helmHandler struct {
	templates map[string]HelmChart
	// tag is the tag of the scenario in progress.
	tag func() string

	mu    sync.Mutex
	built map[string]*builtHelmChart
}

// bindConfig lets the handler list the scenario's copies of the charts.
func (h *helmHandler) bindConfig(get func() Config) { h.tag = func() string { return get().Tag } }

func (h *helmHandler) lookup(name string) (*builtHelmChart, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if b, ok := h.built[name]; ok {
		return b, true
	}
	tmpl, ok := h.templates[name]
	if !ok {
		if m := tagSuffix.FindStringSubmatch(name); m != nil {
			tmpl, ok = h.templates[m[1]]
		}
	}
	if !ok {
		return nil, false
	}
	tmpl.Name = name
	b := buildHelm(tmpl)
	h.built[name] = b
	return b, true
}

func (h *helmHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	path := strings.Trim(r.URL.Path, "/")
	switch {
	case path == "index.yaml":
		h.index(w, r)
	case strings.HasPrefix(path, "charts/") && strings.HasSuffix(path, ".tgz"):
		h.chart(w, r, strings.TrimSuffix(strings.TrimPrefix(path, "charts/"), ".tgz"), false)
	case strings.HasPrefix(path, "charts/") && strings.HasSuffix(path, ".tgz.prov"):
		h.chart(w, r, strings.TrimSuffix(strings.TrimPrefix(path, "charts/"), ".tgz.prov"), true)
	default:
		http.NotFound(w, r)
	}
}

// index lists every chart built so far. A chart enters the index when a
// scenario's copy of it is first asked for, so the index names a scenario's
// charts, which the client asks for after reading it: the copies of the
// templates are built here for the tag in progress.
func (h *helmHandler) index(w http.ResponseWriter, r *http.Request) {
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
	out.WriteString("apiVersion: v1\nentries:\n")
	for _, n := range names {
		b := h.built[n]
		fmt.Fprintf(&out, "  %s:\n", n)
		for i := len(b.versions) - 1; i >= 0; i-- {
			v := b.versions[i]
			fmt.Fprintf(&out, "  - apiVersion: v2\n    name: %s\n    version: %s\n    description: %s\n    urls:\n    - charts/%s-%s.tgz\n", n, v.Version, HelmMarker(n, v.Version), n, v.Version)
			if !b.chart.NoCreated {
				fmt.Fprintf(&out, "    created: %q\n", v.created.Format(time.RFC3339))
			}
			if !b.chart.NoDigest {
				fmt.Fprintf(&out, "    digest: %s\n", v.digest)
			}
		}
	}
	h.mu.Unlock()
	out.WriteString("generated: \"2026-01-01T00:00:00Z\"\n")
	body := []byte(out.String())
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/x-yaml")
	_, _ = w.Write(body)
}

// chart serves charts/<name>-<version>.tgz, or with prov its provenance file
// .tgz.prov, which a chart without a signature does not have.
func (h *helmHandler) chart(w http.ResponseWriter, r *http.Request, file string, prov bool) {
	for i := len(file) - 1; i > 0; i-- {
		if file[i] != '-' {
			continue
		}
		b, ok := h.lookup(file[:i])
		if !ok {
			continue
		}
		for _, v := range b.versions {
			if v.Version != file[i+1:] || b.chart.NoArchive {
				continue
			}
			body, contentType := v.archive, "application/gzip"
			if prov {
				if b.chart.Sig == HelmUnsigned {
					break
				}
				body, contentType = helmProvenance(b.chart, v), "text/plain"
			}
			w.Header().Set("Content-Type", contentType)
			w.Header().Set("Content-Length", fmt.Sprint(len(body)))
			_, _ = w.Write(body)
			return
		}
	}
	http.NotFound(w, r)
}

// helmProvenance is the chart version's provenance file: its metadata and the
// digest of its archive, clear-signed. A bad signature states the digest of
// other bytes, which the signature itself still covers.
func helmProvenance(c HelmChart, v builtHelmVersion) []byte {
	return provenanceFile(c.Name, v.Version, HelmMarker(c.Name, v.Version), v.archive, c.Sig == HelmBadSignature)
}

// provenanceFile is the clear-signed provenance file of the chart name at
// version, whose archive is archive and whose description is description. A bad
// one states the digest of other bytes.
func provenanceFile(name, version, description string, archive []byte, bad bool) []byte {
	sum := sha256.Sum256(archive)
	if bad {
		sum = sha256.Sum256([]byte("not the chart"))
	}
	text := fmt.Sprintf("apiVersion: v2\ndescription: %s\nname: %s\ntype: application\nversion: %s\n\n...\nfiles:\n  %s-%s.tgz: sha256:%s\n",
		description, name, version, name, version, hex.EncodeToString(sum[:]))
	good, _ := aptEntities()
	var out bytes.Buffer
	// The test and the fixture build this file in different processes and must
	// get the same bytes, so the same digests: the signing time is fixed and the
	// random salt the library adds to a signature is left out.
	deterministic := false
	w, err := clearsign.Encode(&out, good.PrivateKey, &packet.Config{
		DefaultHash:                           crypto.SHA256,
		Time:                                  func() time.Time { return time.Unix(1577836800, 0) },
		NonDeterministicSignaturesViaNotation: &deterministic,
	})
	if err != nil {
		panic(err)
	}
	_, _ = w.Write([]byte(text))
	_ = w.Close()
	return out.Bytes()
}

func buildHelm(tmpl HelmChart) *builtHelmChart {
	b := &builtHelmChart{chart: tmpl}
	created := time.Now().UTC()
	vs := tmpl.versions()
	sort.SliceStable(vs, func(i, j int) bool { return vs[i].Version < vs[j].Version })
	for _, v := range vs {
		archive := helmArchive(tmpl, v.Version)
		sum := sha256.Sum256(archive)
		digest := hex.EncodeToString(sum[:])
		if tmpl.BadDigest {
			bad := sha256.Sum256([]byte("not the chart"))
			digest = hex.EncodeToString(bad[:])
		}
		b.versions = append(b.versions, builtHelmVersion{HelmVersion: v, archive: archive, digest: digest, created: created.Add(-v.Age)})
	}
	return b
}

func helmArchive(c HelmChart, version string) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	add := func(name, content string) {
		_ = tw.WriteHeader(&tar.Header{Name: c.Name + "/" + name, Mode: 0o644, Size: int64(len(content)), ModTime: time.Unix(1577836800, 0)})
		_, _ = tw.Write([]byte(content))
	}
	add("Chart.yaml", fmt.Sprintf("apiVersion: v2\nname: %s\nversion: %s\ndescription: %s\ntype: application\n", c.Name, version, HelmMarker(c.Name, version)))
	add("values.yaml", "replicas: 1\n")
	if c.Size > 0 {
		add("files/payload.dat", payload(c.Name, c.Size))
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}
