package fixture

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/google/rpmpack"
)

// RPMSignature is how a package of the rpm fixture is signed.
type RPMSignature string

const (
	// RPMUnsigned carries no signature.
	RPMUnsigned RPMSignature = ""
	// RPMSigned is signed by the key the registry is given.
	RPMSigned RPMSignature = "signed"
	// RPMBadSignature is signed by a key the registry is not given.
	RPMBadSignature RPMSignature = "badsig"
)

// RPMVersion is one published version of a package; its release is "1".
type RPMVersion struct {
	Version string
	// Age is how long before the repository was first served the file was
	// written; it is the file time the repository's primary metadata states.
	Age time.Duration
}

// RPMPackage is a deterministic noarch package served by the rpm fixture. A
// package with no Versions has the single version (Version, Age).
type RPMPackage struct {
	Name     string
	Version  string
	Age      time.Duration
	Versions []RPMVersion
	Sig      RPMSignature
	// BadSum makes the primary metadata list a SHA-256 other than the file's.
	BadSum bool
	// NoFileTime leaves the file time out of the primary metadata.
	NoFileTime bool
	// Size adds a deterministic payload of that many bytes to the package.
	Size int
}

func (p RPMPackage) versions() []RPMVersion {
	if len(p.Versions) > 0 {
		return p.Versions
	}
	return []RPMVersion{{Version: p.Version, Age: p.Age}}
}

// RPMDefaultPackages is the standard package set every scenario repository
// holds, before its name is given the scenario's tag.
func RPMDefaultPackages() []RPMPackage {
	return []RPMPackage{
		{Name: "conf-simple", Version: "1.0-1", Age: aged},
		{Name: "conf-other", Version: "1.0-1", Age: aged},
		{Name: "conf-large", Version: "1.0-1", Age: aged, Size: 3 << 20},
		{Name: "conf-invalid-integrity", Version: "1.0-1", Age: aged, BadSum: true},
		{Name: "conf-fresh", Version: "1.0-1", Age: time.Hour},
		{Name: "conf-aged", Version: "1.0-1", Age: 3 * day},
		{Name: "conf-notime", Version: "1.0-1", NoFileTime: true},
		{Name: "conf-signed", Version: "1.0-1", Age: aged, Sig: RPMSigned},
		{Name: "conf-badsig", Version: "1.0-1", Age: aged, Sig: RPMBadSignature},
		{Name: "conf-versions", Versions: []RPMVersion{{Version: "1.0-1", Age: aged}, {Version: "2.0-1", Age: time.Hour}}},
	}
}

// RPMMarker is the content of the marker file in every fixture package.
func RPMMarker(name, version string) string { return "conformance:" + name + "=" + version }

// RPMPublicKey is the armored public key packages signed as RPMSigned verify
// against: the same key the apt fixture signs with.
func RPMPublicKey() string { return APTPublicKey() }

// RPM returns a handler serving a yum repository of templates, each package
// named for the scenario in progress.
func RPM(templates []RPMPackage) http.Handler {
	return &rpmHandler{templates: templates, built: map[string]*rpmBuilt{}}
}

type rpmHandler struct {
	templates []RPMPackage
	tag       func() string
	licenses  func() map[string]string
	indexSig  func() string

	mu    sync.Mutex
	built map[string]*rpmBuilt
	start time.Time
}

// bindConfig lets the handler list the scenario's copies of the packages and
// declare the licenses a scenario sets.
func (h *rpmHandler) bindConfig(get func() Config) {
	h.tag = func() string { return get().Tag }
	h.licenses = func() map[string]string { return get().Licenses }
	h.indexSig = func() string { return get().IndexSignature }
}

type rpmBuilt struct {
	file    []byte
	sum     string
	name    string
	version string
	license string
	fileAt  int64
	buildAt int64
	size    int
	listed  string
}

func (h *rpmHandler) license(name string) string {
	if h.licenses != nil {
		if l, ok := h.licenses()[name]; ok {
			return l
		}
	}
	return "MIT"
}

func (h *rpmHandler) suffix() string {
	if h.tag != nil {
		if t := h.tag(); t != "" {
			return "-" + t
		}
	}
	return ""
}

func (h *rpmHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	h.mu.Lock()
	if h.start.IsZero() {
		h.start = time.Now().UTC().Truncate(time.Second)
	}
	h.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/")
	switch {
	case path == "repodata/repomd.xml":
		repomd, _ := h.repodata()
		h.serve(w, repomd, "application/xml")
	case path == "repodata/repomd.xml.asc":
		// Signed only when a scenario asks: an unsigned repository is the
		// default, so a package that carries no signature stays unsigned.
		mode := ""
		if h.indexSig != nil {
			mode = h.indexSig()
		}
		if mode == "" {
			http.NotFound(w, r)
			return
		}
		good, _ := aptEntities()
		repomd, _ := h.repodata()
		if mode == IndexBad {
			// A signature by the registered key over a different document: the
			// repomd.xml served is not what was signed.
			repomd = append(append([]byte{}, repomd...), "<!-- tampered -->\n"...)
		}
		var sig bytes.Buffer
		if err := openpgp.ArmoredDetachSign(&sig, good, bytes.NewReader(repomd), nil); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		h.serve(w, sig.Bytes(), "application/pgp-signature")
	case strings.HasPrefix(path, "repodata/") && strings.HasSuffix(path, "-primary.xml.gz"):
		repomd, primary := h.repodata()
		_ = repomd
		if path != "repodata/"+hexSum(primary)+"-primary.xml.gz" {
			http.NotFound(w, r)
			return
		}
		h.serve(w, primary, "application/gzip")
	case strings.HasPrefix(path, "Packages/") && strings.HasSuffix(path, ".rpm"):
		file := strings.TrimPrefix(path, "Packages/")
		for _, t := range h.templates {
			name := t.Name + h.suffix()
			for _, v := range t.versions() {
				if file != fmt.Sprintf("%s-%s.noarch.rpm", name, v.Version) {
					continue
				}
				b := h.pkg(t, name, v)
				w.Header().Set("Content-Type", "application/x-rpm")
				w.Header().Set("Content-Length", fmt.Sprint(len(b.file)))
				_, _ = w.Write(b.file)
				return
			}
		}
		http.NotFound(w, r)
	default:
		http.NotFound(w, r)
	}
}

// rpmVR splits "1.0-1" into its version and release.
func rpmVR(v string) (ver, rel string) {
	i := strings.LastIndex(v, "-")
	if i < 0 {
		return v, "1"
	}
	return v[:i], v[i+1:]
}

func hexSum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func (h *rpmHandler) serve(w http.ResponseWriter, body []byte, contentType string) {
	etag := `"` + hexSum(body)[:16] + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", fmt.Sprint(len(body)))
	_, _ = w.Write(body)
}

func (h *rpmHandler) pkg(t RPMPackage, name string, v RPMVersion) *rpmBuilt {
	license := h.license(name)
	id := fmt.Sprintf("%s|%s|%s", name, v.Version, license)
	h.mu.Lock()
	defer h.mu.Unlock()
	if b, ok := h.built[id]; ok {
		return b
	}
	fileAt := h.start.Add(-v.Age).Unix()
	if t.NoFileTime {
		fileAt = 0
	}
	b := rpmBuild(t, name, v.Version, license, h.start.Add(-v.Age), fileAt)
	h.built[id] = b
	return b
}

// repodata is repomd.xml and the primary file it names.
func (h *rpmHandler) repodata() (repomd, primary []byte) {
	var x bytes.Buffer
	x.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	var n int
	for _, t := range h.templates {
		n += len(t.versions())
	}
	fmt.Fprintf(&x, `<metadata xmlns="http://linux.duke.edu/metadata/common" xmlns:rpm="http://linux.duke.edu/metadata/rpm" packages="%d">`+"\n", n)
	for _, t := range h.templates {
		name := t.Name + h.suffix()
		for _, v := range t.versions() {
			b := h.pkg(t, name, v)
			esc := func(s string) string {
				var e bytes.Buffer
				_ = xml.EscapeText(&e, []byte(s))
				return e.String()
			}
			ver, rel := rpmVR(v.Version)
			fmt.Fprintf(&x, `<package type="rpm"><name>%[1]s</name><arch>noarch</arch><version epoch="0" ver="%[2]s" rel="%[10]s"/>`+
				`<checksum type="sha256" pkgid="YES">%[3]s</checksum><summary>%[4]s</summary><description>%[4]s</description>`+
				`<packager></packager><url></url><time file="%[5]d" build="%[6]d"/><size package="%[7]d" installed="%[8]d" archive="%[8]d"/>`+
				`<location href="Packages/%[1]s-%[2]s-%[10]s.noarch.rpm"/><format><rpm:license>%[9]s</rpm:license><rpm:vendor></rpm:vendor>`+
				`<rpm:group>Unspecified</rpm:group><rpm:buildhost>conformance</rpm:buildhost><rpm:sourcerpm>%[1]s-%[2]s-%[10]s.src.rpm</rpm:sourcerpm>`+
				`<rpm:provides><rpm:entry name="%[1]s" flags="EQ" epoch="0" ver="%[2]s" rel="%[10]s"/></rpm:provides></format></package>`+"\n",
				name, ver, b.listed, esc(RPMMarker(name, v.Version)), b.fileAt, b.buildAt, len(b.file), b.size, esc(b.license), rel)
		}
	}
	x.WriteString("</metadata>\n")
	primary = rpmGzip(x.Bytes())
	// The content tags name every package, so a test can read what the
	// repository holds from the one live-proxied document.
	var content []string
	for _, t := range h.templates {
		for _, v := range t.versions() {
			content = append(content, t.Name+h.suffix()+"-"+v.Version)
		}
	}
	repomd = []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<repomd xmlns="http://linux.duke.edu/metadata/repo" xmlns:rpm="http://linux.duke.edu/metadata/rpm">
  <revision>%d</revision>
  <tags><content>`+strings.Join(content, " ")+`</content></tags>
  <data type="primary">
    <checksum type="sha256">%s</checksum>
    <open-checksum type="sha256">%s</open-checksum>
    <location href="repodata/%s-primary.xml.gz"/>
    <timestamp>%d</timestamp>
    <size>%d</size>
    <open-size>%d</open-size>
  </data>
</repomd>
`, h.start.Unix(), hexSum(primary), hexSum(x.Bytes()), hexSum(primary), h.start.Unix(), len(primary), x.Len()))
	return repomd, primary
}

func rpmGzip(b []byte) []byte {
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.NoCompression)
	_, _ = zw.Write(b)
	_ = zw.Close()
	return buf.Bytes()
}

// rpmBuild builds a noarch package whose only file is the marker.
func rpmBuild(t RPMPackage, name, version, license string, built time.Time, fileAt int64) *rpmBuilt {
	return rpmBuildMarked(t, name, version, license, built, fileAt, RPMMarker(name, version))
}

// RPMPublishedPackage builds an unsigned noarch package of name at version
// whose file holds marker, for a scenario to upload to a hosted registry.
func RPMPublishedPackage(name, version, marker string) []byte {
	return rpmBuildMarked(RPMPackage{}, name, version, "MIT", time.Unix(1577836800, 0), 0, marker).file
}

func rpmBuildMarked(t RPMPackage, name, version, license string, built time.Time, fileAt int64, markerText string) *rpmBuilt {
	ver, rel := rpmVR(version)
	r, err := rpmpack.NewRPM(rpmpack.RPMMetaData{
		Name: name, Version: ver, Release: rel, Arch: "noarch", Summary: markerText,
		Description: markerText, Licence: license, BuildTime: built, BuildHost: "conformance",
		Compressor: "gzip",
	})
	if err != nil {
		panic(err)
	}
	dir := "/opt/conformance/" + name
	marker := []byte(markerText)
	total := len(marker)
	r.AddFile(rpmpack.RPMFile{Name: dir + "/marker.txt", Body: marker, Mode: 0o100644, Owner: "root", Group: "root", MTime: uint32(built.Unix())}) //nolint:gosec // test times
	if t.Size > 0 {
		body := []byte(payload(name, t.Size))
		total += len(body)
		r.AddFile(rpmpack.RPMFile{Name: dir + "/payload.dat", Body: body, Mode: 0o100644, Owner: "root", Group: "root", MTime: uint32(built.Unix())}) //nolint:gosec // test times
	}
	if t.Sig != RPMUnsigned {
		good, other := aptEntities()
		signer := good
		if t.Sig == RPMBadSignature {
			signer = other
		}
		r.SetPGPSigner(func(b []byte) ([]byte, error) {
			var sig bytes.Buffer
			if err := openpgp.DetachSign(&sig, signer, bytes.NewReader(b), nil); err != nil {
				return nil, err
			}
			return sig.Bytes(), nil
		})
	}
	var out bytes.Buffer
	if err := r.Write(&out); err != nil {
		panic(err)
	}
	buildAt := built.Unix()
	if t.NoFileTime {
		buildAt = 0 // the metadata states no time at all
	}
	b := &rpmBuilt{file: out.Bytes(), name: name, version: version, license: license, fileAt: fileAt, buildAt: buildAt, size: total}
	b.sum = hexSum(b.file)
	b.listed = b.sum
	if t.BadSum {
		b.listed = hexSum([]byte("not the package"))
	}
	return b
}
