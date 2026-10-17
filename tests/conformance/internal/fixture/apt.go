package fixture

import (
	"archive/tar"
	"bytes"
	"crypto"
	"crypto/md5"  //nolint:gosec // Debian indexes list MD5 sums
	"crypto/sha1" //nolint:gosec // see above
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/clearsign"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
)

// APTVersion is one published version of a package.
type APTVersion struct {
	Version string
	// Age is how long before the repository was first served the file was
	// "uploaded"; it is the file's Last-Modified.
	Age time.Duration
}

// APTPackage is a deterministic binary package served by the apt fixture. A
// package with no Versions has the single version (Version, Age).
type APTPackage struct {
	Name     string
	Version  string
	Age      time.Duration
	Versions []APTVersion
	// BadSum makes the Packages index list a SHA-256 other than the file's.
	BadSum bool
	// NoLastModified leaves the Last-Modified header off the file.
	NoLastModified bool
	// Size adds a deterministic payload of that many bytes to the package.
	Size int
}

func (p APTPackage) versions() []APTVersion {
	if len(p.Versions) > 0 {
		return p.Versions
	}
	return []APTVersion{{Version: p.Version, Age: p.Age}}
}

// APTDefaultPackages is the standard package set every scenario suite holds,
// before its name is given the scenario's tag.
func APTDefaultPackages() []APTPackage {
	return []APTPackage{
		{Name: "conf-simple", Version: "1.0-1", Age: aged},
		{Name: "conf-other", Version: "1.0-1", Age: aged},
		{Name: "conf-large", Version: "1.0-1", Age: aged, Size: 3 << 20},
		{Name: "conf-invalid-integrity", Version: "1.0-1", Age: aged, BadSum: true},
		{Name: "conf-fresh", Version: "1.0-1", Age: time.Hour},
		{Name: "conf-aged", Version: "1.0-1", Age: 3 * day},
		{Name: "conf-notime", Version: "1.0-1", NoLastModified: true},
		{Name: "conf-versions", Versions: []APTVersion{{Version: "1.0-1", Age: aged}, {Version: "2.0-1", Age: time.Hour}}},
	}
}

// APTMarker is the content of the marker file in every fixture package; tests
// read it back from the installed package.
func APTMarker(name, version string) string { return "conformance:" + name + "=" + version }

// aptSuiteName matches a scenario's suite: conf-<tag>, optionally signed by
// the key the registry holds or by another.
var aptPoolTag = regexp.MustCompile(`-(t[a-z0-9]+)_`)

var aptSuiteName = regexp.MustCompile(`^conf-(t[a-z0-9]+)(?:-(signed|badsig))?$`)

// APTSuite names the suite a scenario's tag has, signed as sig says: "" for
// not at all, "signed" or "badsig".
func APTSuite(tag, sig string) string {
	if sig == "" {
		return "conf-" + tag
	}
	return "conf-" + tag + "-" + sig
}

// aptKeyReader is a source of bytes that is the same on every run, so the
// fixture and the test derive the same signing keys.
func aptKeyReader(seed string) io.Reader {
	var s [32]byte
	copy(s[:], seed)
	return rand.NewChaCha8(s)
}

var (
	aptKeyOnce        sync.Once
	aptGood, aptOther *openpgp.Entity
)

func aptEntities() (good, other *openpgp.Entity) {
	aptKeyOnce.Do(func() {
		make := func(seed string) *openpgp.Entity {
			cfg := &packet.Config{
				Algorithm: packet.PubKeyAlgoEdDSA, Rand: aptKeyReader(seed), DefaultHash: crypto.SHA256,
				Time: func() time.Time { return time.Unix(1577836800, 0) },
			}
			e, err := openpgp.NewEntity("conformance "+seed, "", seed+"@conformance.test", cfg)
			if err != nil {
				panic(err)
			}
			return e
		}
		aptGood, aptOther = make("apt-good"), make("apt-other")
	})
	return aptGood, aptOther
}

// APTPublicKey is the armored public key of the repository key the registry is
// given.
func APTPublicKey() string {
	good, _ := aptEntities()
	var buf bytes.Buffer
	w, _ := armor.Encode(&buf, openpgp.PublicKeyType, nil)
	_ = good.Serialize(w)
	_ = w.Close()
	return buf.String()
}

type aptFile struct {
	name     string
	deb      []byte
	sha256   string
	md5      string
	sha1     string
	version  string
	modified time.Time
	listed   string // the sha256 the index lists
}

type aptSuiteBuilt struct {
	files    []aptFile
	packages []byte // the Packages index
	release  []byte
	inrel    []byte
	relgpg   []byte
}

// APT returns a handler serving an apt repository of templates, each suite
// named for a scenario's tag.
func APT(templates []APTPackage) http.Handler {
	return &aptHandler{templates: templates, built: map[string]*aptSuiteBuilt{}}
}

type aptHandler struct {
	templates []APTPackage

	mu    sync.Mutex
	built map[string]*aptSuiteBuilt
}

func (h *aptHandler) suite(name string) (*aptSuiteBuilt, bool) {
	m := aptSuiteName.FindStringSubmatch(name)
	if m == nil {
		return nil, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if s, ok := h.built[name]; ok {
		return s, true
	}
	s := h.build(name, m[1], m[2])
	h.built[name] = s
	return s, true
}

func (h *aptHandler) build(suite, tag, sig string) *aptSuiteBuilt {
	created := time.Now().UTC()
	s := &aptSuiteBuilt{}
	var pkgs bytes.Buffer
	for _, t := range h.templates {
		name := t.Name + "-" + tag
		for _, v := range t.versions() {
			deb := aptDeb(name, v.Version, t.Size)
			sum := sha256.Sum256(deb)
			m5 := md5.Sum(deb)  //nolint:gosec // see the import
			s1 := sha1.Sum(deb) //nolint:gosec // see the import
			f := aptFile{
				name: fmt.Sprintf("%s_%s_all.deb", name, v.Version), deb: deb, version: v.Version,
				sha256: hex.EncodeToString(sum[:]), md5: hex.EncodeToString(m5[:]), sha1: hex.EncodeToString(s1[:]),
				modified: created.Add(-v.Age).Truncate(time.Second),
			}
			f.listed = f.sha256
			if t.BadSum {
				bad := sha256.Sum256([]byte("not the package"))
				f.listed = hex.EncodeToString(bad[:])
			}
			if t.NoLastModified {
				f.modified = time.Time{}
			}
			s.files = append(s.files, f)
			fmt.Fprintf(&pkgs, "Package: %s\nVersion: %s\nArchitecture: all\nMaintainer: Conformance <conformance@example.test>\nInstalled-Size: 1\nDescription: %s\nFilename: %s\nSize: %d\nMD5sum: %s\nSHA1: %s\nSHA256: %s\n\n",
				name, v.Version, APTMarker(name, v.Version), aptPoolPath(name, f.name), len(deb), f.md5, f.sha1, f.listed)
		}
	}
	s.packages = pkgs.Bytes()
	gzPackages := gzipStored(s.packages)

	var rel bytes.Buffer
	fmt.Fprintf(&rel, "Origin: conformance\nLabel: conformance\nSuite: %[1]s\nCodename: %[1]s\nDate: %[2]s\nArchitectures: amd64\nComponents: main\nDescription: conformance fixture\nAcquire-By-Hash: no\nSHA256:\n", suite, created.Format(time.RFC1123Z))
	// apt keys an index by its uncompressed name, so that is listed; only the
	// compressed form is served, leaving a client no other form to fall back to.
	plain := sha256.Sum256(s.packages)
	fmt.Fprintf(&rel, " %s %d main/binary-amd64/Packages\n", hex.EncodeToString(plain[:]), len(s.packages))
	sum := sha256.Sum256(gzPackages)
	fmt.Fprintf(&rel, " %s %d main/binary-amd64/Packages.gz\n", hex.EncodeToString(sum[:]), len(gzPackages))
	s.release = rel.Bytes()
	good, other := aptEntities()
	signer := good
	if sig == "badsig" {
		signer = other
	}
	if sig != "" {
		cfg := &packet.Config{DefaultHash: crypto.SHA256}
		var in bytes.Buffer
		w, _ := clearsign.Encode(&in, signer.PrivateKey, cfg)
		_, _ = w.Write(s.release)
		_ = w.Close()
		s.inrel = in.Bytes()
		var det bytes.Buffer
		_ = openpgp.ArmoredDetachSign(&det, signer, bytes.NewReader(s.release), cfg)
		s.relgpg = det.Bytes()
	}
	return s
}

func aptPoolPath(pkg, file string) string {
	return fmt.Sprintf("pool/main/%s/%s/%s", string(pkg[0]), pkg, file)
}

func (h *aptHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/")
	switch {
	case strings.HasPrefix(path, "dists/"):
		parts := strings.SplitN(strings.TrimPrefix(path, "dists/"), "/", 2)
		if len(parts) != 2 {
			http.NotFound(w, r)
			return
		}
		s, ok := h.suite(parts[0])
		if !ok {
			http.NotFound(w, r)
			return
		}
		serveAPTIndex(w, r, s, parts[1])
	case strings.HasPrefix(path, "pool/"):
		h.pool(w, r, path)
	default:
		http.NotFound(w, r)
	}
}

func serveAPTIndex(w http.ResponseWriter, r *http.Request, s *aptSuiteBuilt, rest string) {
	var body []byte
	switch {
	case rest == "Release":
		body = s.release
	case rest == "InRelease" && s.inrel != nil:
		body = s.inrel
	case rest == "Release.gpg" && s.relgpg != nil:
		body = s.relgpg
	case rest == "main/binary-amd64/Packages.gz":
		body = gzipStored(s.packages)
	default:
		http.NotFound(w, r)
		return
	}
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Length", fmt.Sprint(len(body)))
	_, _ = w.Write(body)
}

func (h *aptHandler) pool(w http.ResponseWriter, r *http.Request, path string) {
	file := path[strings.LastIndex(path, "/")+1:]
	// The scenario's tag is in the package name; its files are the same in the
	// signed and unsigned suites, so the plain suite serves them whether or not
	// anything asked for its listing first.
	m := aptPoolTag.FindStringSubmatch(file)
	if m == nil {
		http.NotFound(w, r)
		return
	}
	s, ok := h.suite("conf-" + m[1])
	if !ok {
		http.NotFound(w, r)
		return
	}
	for _, f := range s.files {
		if f.name != file || aptPoolPath(strings.SplitN(f.name, "_", 2)[0], f.name) != path {
			continue
		}
		if !f.modified.IsZero() {
			w.Header().Set("Last-Modified", f.modified.UTC().Format(http.TimeFormat))
		}
		w.Header().Set("Content-Type", "application/vnd.debian.binary-package")
		w.Header().Set("Content-Length", fmt.Sprint(len(f.deb)))
		_, _ = w.Write(f.deb)
		return
	}
	http.NotFound(w, r)
}

// aptDeb builds a .deb of the package: an ar archive of debian-binary, a
// control archive and a data archive that holds the marker.
func aptDeb(name, version string, size int) []byte {
	tarGz := func(files map[string]string, order []string) []byte {
		var buf bytes.Buffer
		tw := tar.NewWriter(&buf)
		for _, n := range order {
			if strings.HasSuffix(n, "/") {
				_ = tw.WriteHeader(&tar.Header{Name: n, Typeflag: tar.TypeDir, Mode: 0o755, ModTime: time.Unix(1577836800, 0)})
				continue
			}
			c := files[n]
			_ = tw.WriteHeader(&tar.Header{Name: n, Mode: 0o644, Size: int64(len(c)), ModTime: time.Unix(1577836800, 0)})
			_, _ = tw.Write([]byte(c))
		}
		_ = tw.Close()
		return gzipStored(buf.Bytes())
	}
	control := fmt.Sprintf("Package: %s\nVersion: %s\nArchitecture: all\nMaintainer: Conformance <conformance@example.test>\nInstalled-Size: 1\nDescription: %s\n", name, version, APTMarker(name, version))
	ctl := tarGz(map[string]string{"./control": control}, []string{"./control"})
	// Not under /usr/share/doc: Debian's container images exclude it.
	data := map[string]string{"./opt/conformance/" + name + "/marker.txt": APTMarker(name, version)}
	order := []string{"./opt/", "./opt/conformance/", "./opt/conformance/" + name + "/", "./opt/conformance/" + name + "/marker.txt"}
	if size > 0 {
		data["./opt/conformance/"+name+"/payload.dat"] = payload(name, size)
		order = append(order, "./opt/conformance/"+name+"/payload.dat")
	}
	dat := tarGz(data, order)

	var ar bytes.Buffer
	ar.WriteString("!<arch>\n")
	member := func(name string, content []byte) {
		fmt.Fprintf(&ar, "%-16s%-12d%-6d%-6d%-8s%-10d`\n", name, 1577836800, 0, 0, "100644", len(content))
		ar.Write(content)
		if len(content)%2 == 1 {
			ar.WriteByte('\n')
		}
	}
	member("debian-binary", []byte("2.0\n"))
	member("control.tar.gz", ctl)
	member("data.tar.gz", dat)
	return ar.Bytes()
}
