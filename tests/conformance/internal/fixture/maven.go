package fixture

import (
	"archive/zip"
	"bytes"
	"crypto/md5"  //nolint:gosec // Maven publishes MD5 and SHA-1 sidecars
	"crypto/sha1" //nolint:gosec // see above
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"

	"github.com/kurra-dev/kurra/tests/conformance/internal/sigstoretest"
)

// MavenSignature is how the files of a Maven artifact are signed.
type MavenSignature string

const (
	// MavenUnsigned publishes no .asc.
	MavenUnsigned MavenSignature = ""
	// MavenSigned publishes an .asc by the key the registry is given.
	MavenSigned MavenSignature = "signed"
	// MavenBadSignature publishes an .asc by that key over other bytes than
	// the file's, so it does not verify.
	MavenBadSignature MavenSignature = "badsig"
)

// MavenAttestation is whose Sigstore bundle, if any, is published beside the
// files of a Maven artifact (<file>.sigstore.json).
type MavenAttestation string

const (
	// MavenNoAttestation publishes no bundle.
	MavenNoAttestation MavenAttestation = ""
	// MavenAttested publishes a bundle made by the suite's own Sigstore, which
	// verifies only where the organization's trust root names it.
	MavenAttested MavenAttestation = "attested"
	// MavenBadAttestation publishes a bundle made by a Sigstore nothing trusts,
	// so it does not verify anywhere.
	MavenBadAttestation MavenAttestation = "badattest"
)

// MavenPublicKey is the armored public key signed artifacts verify against: the
// same key the apt fixture signs with.
func MavenPublicKey() string { return APTPublicKey() }

// MavenVersion is one released version of an artifact.
type MavenVersion struct {
	Version string
	// Age is how long before the artifact was first served this version was
	// "deployed"; it is the Last-Modified of its files.
	Age time.Duration
}

// MavenArtifact is a deterministic artifact served by the Maven fixture. An
// artifact with no Versions has the single version (Version, Age).
type MavenArtifact struct {
	Group    string
	Artifact string
	Version  string
	Age      time.Duration
	Versions []MavenVersion
	// Requires are artifacts ("group:artifact", by template) every version
	// depends on, at 1.0.0.
	Requires []string
	// BadSha256 makes the published .sha256 of the jar not match it.
	BadSha256 bool
	// NoLastModified leaves the Last-Modified header off the files.
	NoLastModified bool
	// Size adds a deterministic payload of that many bytes to the jar.
	Size int
	// Sig signs the POM and the jar.
	Sig MavenSignature
	// Attestation publishes a Sigstore bundle beside the POM and the jar.
	Attestation MavenAttestation
}

func (a MavenArtifact) versions() []MavenVersion {
	if len(a.Versions) > 0 {
		return a.Versions
	}
	return []MavenVersion{{Version: a.Version, Age: a.Age}}
}

// MavenMarker is the content of marker.txt in every fixture jar; tests read
// it back from the local repository to prove the right bytes were installed.
func MavenMarker(group, artifact, version string) string {
	return "conformance:" + group + ":" + artifact + ":" + version
}

// MavenDefaultArtifacts is the standard artifact set the Maven scenarios use.
// A copy whose group carries a "-t<tag>" suffix ("conf-t4") is independent of
// every other copy.
func MavenDefaultArtifacts() []MavenArtifact {
	var lookalikes []MavenArtifact
	for _, c := range MavenLookalikes() {
		g, a, _ := strings.Cut(c, ":")
		lookalikes = append(lookalikes, MavenArtifact{Group: g, Artifact: a, Version: "1.0.0", Age: aged})
	}
	return append(lookalikes, []MavenArtifact{
		{Group: "conf", Artifact: "simple", Version: "1.0.0", Age: aged},
		{Group: "conf", Artifact: "signed", Version: "1.0.0", Age: aged, Sig: MavenSigned},
		{Group: "conf", Artifact: "badsig", Version: "1.0.0", Age: aged, Sig: MavenBadSignature},
		{Group: "conf", Artifact: "attested", Version: "1.0.0", Age: aged, Attestation: MavenAttested},
		{Group: "conf", Artifact: "badattest", Version: "1.0.0", Age: aged, Attestation: MavenBadAttestation},
		{Group: "conf", Artifact: "transitive", Version: "1.0.0", Age: aged, Requires: []string{"conf:simple"}},
		// Under a group of its own: a reservation covers a whole group, and the
		// reservation scenarios need an artifact it leaves alone.
		{Group: "conf-b", Artifact: "large", Version: "1.0.0", Age: aged, Size: 3 << 20},
		{Group: "conf", Artifact: "invalid-integrity", Version: "1.0.0", Age: aged, BadSha256: true},
		{Group: "conf", Artifact: "fresh", Version: "1.0.0", Age: time.Hour},
		{Group: "conf", Artifact: "aged", Version: "1.0.0", Age: 3 * day},
		{Group: "conf", Artifact: "notime", Version: "1.0.0", NoLastModified: true},
		{Group: "conf", Artifact: "versions", Versions: []MavenVersion{
			{Version: "1.0.0", Age: aged},
			{Version: "2.0.0", Age: time.Hour},
		}},
	}...)
}

// MavenLookalikes are untagged "group:artifact" names close to well-known
// artifacts, for the typosquat-detection scenarios. They are served as
// ordinary old artifacts.
func MavenLookalikes() []string {
	return []string{"org.apache.commonss:commons-lang3", "com.google.guavaa:guavaa", "org.apache.commons:commons-lang3-ui"}
}

type builtMavenVersion struct {
	MavenVersion
	pom, jar []byte
	modified time.Time
}

type builtMavenArtifact struct {
	artifact MavenArtifact
	versions []builtMavenVersion
}

// Maven returns a handler speaking the Maven 2 repository layout for
// templates.
func Maven(templates []MavenArtifact) http.Handler {
	byKey := map[string]MavenArtifact{}
	for _, a := range templates {
		byKey[a.Group+":"+a.Artifact] = a
	}
	return &mavenHandler{templates: byKey, built: map[string]*builtMavenArtifact{}}
}

type mavenHandler struct {
	templates map[string]MavenArtifact

	mu    sync.Mutex
	built map[string]*builtMavenArtifact
}

func (h *mavenHandler) lookup(group, artifact string) (*builtMavenArtifact, bool) {
	key := group + ":" + artifact
	h.mu.Lock()
	defer h.mu.Unlock()
	if b, ok := h.built[key]; ok {
		return b, true
	}
	tmpl, tag, ok := h.template(group, artifact)
	if !ok {
		return nil, false
	}
	b := buildMaven(tmpl, group, tag, h.templates)
	h.built[key] = b
	return b, true
}

// template finds the template a coordinate is a copy of: the coordinate
// itself, or one whose group carries a scenario tag.
func (h *mavenHandler) template(group, artifact string) (MavenArtifact, string, bool) {
	if t, ok := h.templates[group+":"+artifact]; ok {
		return t, "", true
	}
	if m := tagSuffix.FindStringSubmatch(group); m != nil {
		if t, ok := h.templates[m[1]+":"+artifact]; ok {
			return t, m[2], true
		}
	}
	return MavenArtifact{}, "", false
}

func (h *mavenHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 3 {
		http.NotFound(w, r)
		return
	}
	file := parts[len(parts)-1]
	if base, _ := splitChecksum(file); base == "maven-metadata.xml" {
		artifact := parts[len(parts)-2]
		group := strings.Join(parts[:len(parts)-2], ".")
		b, ok := h.lookup(group, artifact)
		if !ok {
			http.NotFound(w, r)
			return
		}
		body := mavenMetadata(b)
		if file == "maven-metadata.xml" {
			sum := sha256.Sum256(body)
			etag := `"` + hex.EncodeToString(sum[:8]) + `"`
			w.Header().Set("ETag", etag)
			if r.Header.Get("If-None-Match") == etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
		serveMavenFile(w, r, file, body, time.Time{})
		return
	}
	if len(parts) < 4 {
		http.NotFound(w, r)
		return
	}
	version, artifact := parts[len(parts)-2], parts[len(parts)-3]
	group := strings.Join(parts[:len(parts)-3], ".")
	b, ok := h.lookup(group, artifact)
	if !ok {
		http.NotFound(w, r)
		return
	}
	base, _ := splitChecksum(file)
	for _, v := range b.versions {
		if v.Version != version {
			continue
		}
		var body []byte
		switch base {
		case artifact + "-" + version + ".pom":
			body = v.pom
		case artifact + "-" + version + ".jar":
			body = v.jar
		case artifact + "-" + version + ".pom.asc", artifact + "-" + version + ".jar.asc":
			if b.artifact.Sig == MavenUnsigned {
				http.NotFound(w, r)
				return
			}
			signed := v.pom
			if strings.HasSuffix(base, ".jar.asc") {
				signed = v.jar
			}
			body = mavenSignature(signed, b.artifact.Sig)
		case artifact + "-" + version + ".pom.sigstore.json", artifact + "-" + version + ".jar.sigstore.json":
			if b.artifact.Attestation == MavenNoAttestation {
				http.NotFound(w, r)
				return
			}
			attested := v.pom
			if strings.HasSuffix(base, ".jar.sigstore.json") {
				attested = v.jar
			}
			bundle, err := mavenBundle(b.artifact, version, attested)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			body = bundle
		default:
			http.NotFound(w, r)
			return
		}
		modified := v.modified
		if b.artifact.NoLastModified {
			modified = time.Time{}
		}
		if strings.HasSuffix(base, ".jar") && b.artifact.BadSha256 && strings.HasSuffix(file, ".sha256") {
			// A digest of other bytes than the jar's.
			sum := sha256.Sum256([]byte("not the jar"))
			writeMaven(w, r, []byte(hex.EncodeToString(sum[:])), modified)
			return
		}
		serveMavenFile(w, r, file, body, modified)
		return
	}
	http.NotFound(w, r)
}

// splitChecksum splits a checksum sidecar's name into the file it describes
// and the algorithm; a file that is not a sidecar is its own base.
func splitChecksum(name string) (base, algorithm string) {
	for _, algo := range []string{"sha1", "md5", "sha256", "sha512"} {
		if strings.HasSuffix(name, "."+algo) {
			return strings.TrimSuffix(name, "."+algo), algo
		}
	}
	return name, ""
}

// serveMavenFile serves body, or its checksum when file names a sidecar.
func serveMavenFile(w http.ResponseWriter, r *http.Request, file string, body []byte, modified time.Time) {
	if _, algo := splitChecksum(file); algo != "" {
		var sum string
		switch algo {
		case "sha1":
			s := sha1.Sum(body) //nolint:gosec // see the import
			sum = hex.EncodeToString(s[:])
		case "md5":
			s := md5.Sum(body) //nolint:gosec // see the import
			sum = hex.EncodeToString(s[:])
		case "sha256":
			s := sha256.Sum256(body)
			sum = hex.EncodeToString(s[:])
		case "sha512":
			s := sha512.Sum512(body)
			sum = hex.EncodeToString(s[:])
		}
		body = []byte(sum)
	}
	writeMaven(w, r, body, modified)
}

func writeMaven(w http.ResponseWriter, _ *http.Request, body []byte, modified time.Time) {
	if !modified.IsZero() {
		w.Header().Set("Last-Modified", modified.UTC().Format(http.TimeFormat))
	}
	w.Header().Set("Content-Length", fmt.Sprint(len(body)))
	_, _ = w.Write(body)
}

// MavenDeployFile is one file a deploy PUTs, at its path below the repository
// root.
type MavenDeployFile struct {
	Path string
	Body []byte
}

// MavenDeployment returns the files a deploy of group:artifact at version
// PUTs, in the order that commits it last: the jar, the POM, their signatures
// when sig says to sign them, and the artifact's maven-metadata.xml.
func MavenDeployment(group, artifact, version string, sig MavenSignature) []MavenDeployFile {
	b := buildMaven(MavenArtifact{Group: group, Artifact: artifact, Version: version, Sig: sig}, group, "", nil)
	v := b.versions[0]
	dir := strings.ReplaceAll(group, ".", "/") + "/" + artifact
	base := dir + "/" + version + "/" + artifact + "-" + version
	files := []MavenDeployFile{{base + ".jar", v.jar}, {base + ".pom", v.pom}}
	if sig != MavenUnsigned {
		files = append(files,
			MavenDeployFile{base + ".jar.asc", mavenSignature(v.jar, sig)},
			MavenDeployFile{base + ".pom.asc", mavenSignature(v.pom, sig)})
	}
	return append(files, MavenDeployFile{dir + "/maven-metadata.xml", mavenMetadata(b)})
}

// mavenBundle is the Sigstore bundle of file, a content file of a at version,
// by the authority a's Attestation names.
func mavenBundle(a MavenArtifact, version string, file []byte) ([]byte, error) {
	trusted, untrusted, err := sigstoretest.Shared()
	if err != nil {
		return nil, err
	}
	authority := trusted
	if a.Attestation == MavenBadAttestation {
		authority = untrusted
	}
	id := sigstoretest.DefaultIdentity
	sum := sha256.Sum256(file)
	return authority.Bundle(id, sigstoretest.Statement(
		fmt.Sprintf("pkg:maven/%s/%s@%s", a.Group, a.Artifact, version), "sha256", hex.EncodeToString(sum[:]), id))
}

// mavenSignature is the armored detached signature of content.
func mavenSignature(content []byte, sig MavenSignature) []byte {
	good, _ := aptEntities()
	signed := content
	if sig == MavenBadSignature {
		signed = append(append([]byte{}, content...), "tampered"...)
	}
	var out bytes.Buffer
	if err := openpgp.ArmoredDetachSign(&out, good, bytes.NewReader(signed), nil); err != nil {
		panic(err)
	}
	return out.Bytes()
}

func mavenMetadata(b *builtMavenArtifact) []byte {
	var versions []string
	for _, v := range b.versions {
		versions = append(versions, v.Version)
	}
	sort.Strings(versions)
	var out bytes.Buffer
	fmt.Fprintf(&out, "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<metadata>\n  <groupId>%s</groupId>\n  <artifactId>%s</artifactId>\n  <versioning>\n",
		b.artifact.Group, b.artifact.Artifact)
	if len(versions) > 0 {
		fmt.Fprintf(&out, "    <latest>%[1]s</latest>\n    <release>%[1]s</release>\n", versions[len(versions)-1])
	}
	out.WriteString("    <versions>\n")
	for _, v := range versions {
		fmt.Fprintf(&out, "      <version>%s</version>\n", v)
	}
	out.WriteString("    </versions>\n    <lastUpdated>20260101000000</lastUpdated>\n  </versioning>\n</metadata>\n")
	return out.Bytes()
}

// buildMaven instantiates tmpl under group (a tagged copy when tag is set).
func buildMaven(tmpl MavenArtifact, group, tag string, all map[string]MavenArtifact) *builtMavenArtifact {
	a := tmpl
	a.Group = group
	b := &builtMavenArtifact{artifact: a}
	created := time.Now().UTC()
	for _, v := range tmpl.versions() {
		var requires []string
		for _, dep := range tmpl.Requires {
			if _, ok := all[dep]; ok && tag != "" {
				g, art, _ := strings.Cut(dep, ":")
				dep = g + "-" + tag + ":" + art
			}
			requires = append(requires, dep)
		}
		b.versions = append(b.versions, builtMavenVersion{
			MavenVersion: v,
			pom:          mavenPom(a, v.Version, requires),
			jar:          mavenJar(a, v.Version),
			modified:     created.Add(-v.Age).Truncate(time.Second),
		})
	}
	return b
}

func mavenPom(a MavenArtifact, version string, requires []string) []byte {
	var out bytes.Buffer
	fmt.Fprintf(&out, "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<project xmlns=\"http://maven.apache.org/POM/4.0.0\">\n  <modelVersion>4.0.0</modelVersion>\n  <groupId>%s</groupId>\n  <artifactId>%s</artifactId>\n  <version>%s</version>\n  <description>%s</description>\n",
		a.Group, a.Artifact, version, MavenMarker(a.Group, a.Artifact, version))
	if len(requires) > 0 {
		out.WriteString("  <dependencies>\n")
		for _, dep := range requires {
			g, art, _ := strings.Cut(dep, ":")
			fmt.Fprintf(&out, "    <dependency>\n      <groupId>%s</groupId>\n      <artifactId>%s</artifactId>\n      <version>1.0.0</version>\n    </dependency>\n", g, art)
		}
		out.WriteString("  </dependencies>\n")
	}
	out.WriteString("</project>\n")
	return out.Bytes()
}

func mavenJar(a MavenArtifact, version string) []byte {
	files := []struct{ name, content string }{
		{"META-INF/MANIFEST.MF", "Manifest-Version: 1.0\n"},
		{"marker.txt", MavenMarker(a.Group, a.Artifact, version)},
	}
	if a.Size > 0 {
		files = append(files, struct{ name, content string }{"payload.dat", payload(a.Group+":"+a.Artifact, a.Size)})
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		w, _ := zw.CreateHeader(&zip.FileHeader{Name: f.name, Method: zip.Deflate, Modified: time.Unix(1577836800, 0)})
		_, _ = w.Write([]byte(f.content))
	}
	_ = zw.Close()
	return buf.Bytes()
}
