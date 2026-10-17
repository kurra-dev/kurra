package fixture

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto"
	"crypto/rsa"
	"crypto/sha1" //nolint:gosec // apk's embedded file checksums and index checksums are SHA-1
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"math/big"
	"math/rand/v2"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

// APKArch is the architecture of every fixture package.
const APKArch = "x86_64"

// APKKeyName is the name the fixture's signing keys go by: the registry's key
// is registered under it and the client's trusted key file carries it.
const APKKeyName = "conformance.rsa.pub"

// APKVersion is one published version of a package.
type APKVersion struct {
	Version string
	// Age is how long before the repository was first served the package was
	// built; it is the build time the index states.
	Age time.Duration
}

// APKPackage is a deterministic package served by the apk fixture. A package
// with no Versions has the single version (Version, Age).
type APKPackage struct {
	Name     string
	Version  string
	Age      time.Duration
	Versions []APKVersion
	// NoBuildTime leaves the build time out of the index and the package.
	NoBuildTime bool
	// Size adds a deterministic payload of that many bytes to the package.
	Size int
}

func (p APKPackage) versions() []APKVersion {
	if len(p.Versions) > 0 {
		return p.Versions
	}
	return []APKVersion{{Version: p.Version, Age: p.Age}}
}

// APKDefaultPackages is the standard package set every scenario repository
// holds, before its name is given the scenario's tag.
func APKDefaultPackages() []APKPackage {
	return []APKPackage{
		{Name: "conf-simple", Version: "1.0-r0", Age: aged},
		{Name: "conf-other", Version: "1.0-r0", Age: aged},
		{Name: "conf-large", Version: "1.0-r0", Age: aged, Size: 3 << 20},
		{Name: "conf-fresh", Version: "1.0-r0", Age: time.Hour},
		{Name: "conf-aged", Version: "1.0-r0", Age: 3 * day},
		{Name: "conf-notime", Version: "1.0-r0", NoBuildTime: true},
		{Name: "conf-versions", Versions: []APKVersion{{Version: "1.0-r0", Age: aged}, {Version: "2.0-r0", Age: time.Hour}}},
	}
}

// APKMarker is the content of the marker file in every fixture package.
func APKMarker(name, version string) string { return "conformance:" + name + "=" + version }

// APKRepository names the repository a scenario's tag has, signed as sig says:
// "" for not at all, "signed" (by the key the registry is given) or "badsig".
func APKRepository(tag, sig string) string {
	if sig == "" {
		return tag
	}
	return tag + "-" + sig
}

var apkRepoName = regexp.MustCompile(`^(t[a-z0-9]+)(?:-(signed|badsig))?$`)

var (
	apkKeyOnce        sync.Once
	apkGood, apkOther *rsa.PrivateKey
)

// apkDeterministicKey derives a 2048-bit RSA key from seed, so the fixture and
// the test, which are separate processes, agree on it without a key file.
func apkDeterministicKey(seed string) *rsa.PrivateKey {
	var s [32]byte
	copy(s[:], seed)
	rng := rand.New(rand.NewChaCha8(s))
	prime := func() *big.Int {
		b := make([]byte, 128)
		for {
			for i := 0; i < len(b); i += 8 {
				v := rng.Uint64()
				for j := 0; j < 8; j++ {
					b[i+j] = byte(v >> (8 * j))
				}
			}
			b[0] |= 0xc0 // full length
			b[len(b)-1] |= 1
			p := new(big.Int).SetBytes(b)
			for ; !p.ProbablyPrime(20); p.Add(p, big.NewInt(2)) {
			}
			return p
		}
	}
	e := big.NewInt(65537)
	for {
		p, q := prime(), prime()
		if p.Cmp(q) == 0 {
			continue
		}
		n := new(big.Int).Mul(p, q)
		phi := new(big.Int).Mul(new(big.Int).Sub(p, big.NewInt(1)), new(big.Int).Sub(q, big.NewInt(1)))
		d := new(big.Int).ModInverse(e, phi)
		if d == nil || n.BitLen() != 2048 {
			continue
		}
		key := &rsa.PrivateKey{PublicKey: rsa.PublicKey{N: n, E: 65537}, D: d, Primes: []*big.Int{p, q}}
		if key.Validate() != nil {
			continue
		}
		key.Precompute()
		return key
	}
}

func apkKeys() (good, other *rsa.PrivateKey) {
	apkKeyOnce.Do(func() {
		apkGood, apkOther = apkDeterministicKey("apk-good"), apkDeterministicKey("apk-other")
	})
	return apkGood, apkOther
}

// APKPublicKey is the PEM public key of the repository key: what the registry
// is registered with and the client trusts.
func APKPublicKey() string {
	good, _ := apkKeys()
	der, err := x509.MarshalPKIXPublicKey(&good.PublicKey)
	if err != nil {
		panic(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

// APK returns a handler serving an apk repository of templates, a repository
// per scenario tag at every branch.
func APK(templates []APKPackage) http.Handler {
	return &apkHandler{templates: templates, built: map[string]*apkBuilt{}}
}

type apkHandler struct {
	templates []APKPackage
	licenses  func() map[string]string
	indexSig  func() string

	mu    sync.Mutex
	built map[string]*apkBuilt
	start time.Time
}

// bindConfig lets the handler declare the licenses a scenario sets and sign
// its index as the scenario says.
func (h *apkHandler) bindConfig(get func() Config) {
	h.licenses = func() map[string]string { return get().Licenses }
	h.indexSig = func() string { return get().IndexSignature }
}

type apkBuilt struct {
	file    []byte
	control []byte
	built   int64
	name    string
	version string
	license string
}

func (h *apkHandler) license(name string) string {
	if h.licenses != nil {
		if l, ok := h.licenses()[name]; ok {
			return l
		}
	}
	return "MIT"
}

var apkBranch = regexp.MustCompile(`^(v[0-9]{1,4}\.[0-9]{1,4}|edge|latest-stable)$`)

func (h *apkHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	segs := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if len(segs) != 4 || !apkBranch.MatchString(segs[0]) || segs[2] != APKArch {
		http.NotFound(w, r)
		return
	}
	m := apkRepoName.FindStringSubmatch(segs[1])
	if m == nil {
		http.NotFound(w, r)
		return
	}
	tag, sig := m[1], m[2]
	h.mu.Lock()
	if h.start.IsZero() {
		h.start = time.Now().UTC().Truncate(time.Second)
	}
	h.mu.Unlock()

	var key *rsa.PrivateKey
	good, other := apkKeys()
	switch sig {
	case "signed":
		key = good
	case "badsig":
		key = other
	}
	if segs[3] == "APKINDEX.tar.gz" {
		indexKey := good
		if h.indexSig != nil && h.indexSig() == IndexBad {
			indexKey = other
		}
		h.serveIndex(w, tag, key, indexKey)
		return
	}
	if !strings.HasSuffix(segs[3], ".apk") {
		http.NotFound(w, r)
		return
	}
	for _, t := range h.templates {
		name := t.Name + "-" + tag
		for _, v := range t.versions() {
			if segs[3] != name+"-"+v.Version+".apk" {
				continue
			}
			b := h.pkg(t, name, v, key)
			w.Header().Set("Content-Type", "application/vnd.android.package-archive")
			w.Header().Set("Content-Length", fmt.Sprint(len(b.file)))
			_, _ = w.Write(b.file)
			return
		}
	}
	http.NotFound(w, r)
}

func (h *apkHandler) pkg(t APKPackage, name string, v APKVersion, key *rsa.PrivateKey) *apkBuilt {
	license := h.license(name)
	id := fmt.Sprintf("%s|%s|%s|%t", name, v.Version, license, key != nil)
	if key != nil {
		id += fmt.Sprint(key.N.Bytes()[:4])
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if b, ok := h.built[id]; ok {
		return b
	}
	var built int64
	if !t.NoBuildTime {
		built = h.start.Add(-v.Age).Unix()
	}
	b := apkBuild(name, v.Version, license, built, t.Size, key)
	h.built[id] = b
	return b
}

func (h *apkHandler) serveIndex(w http.ResponseWriter, tag string, pkgKey, indexKey *rsa.PrivateKey) {
	var content strings.Builder
	for _, t := range h.templates {
		name := t.Name + "-" + tag
		for _, v := range t.versions() {
			b := h.pkg(t, name, v, pkgKey)
			sum := sha1.Sum(b.control) //nolint:gosec // see the import
			fmt.Fprintf(&content, "C:Q1%s\nP:%s\nV:%s\nA:%s\nS:%d\nI:%d\nT:%s\nU:https://example.test\nL:%s\no:%s\nm:Conformance <conformance@example.test>\n",
				base64.StdEncoding.EncodeToString(sum[:]), name, v.Version, APKArch, len(b.file), 1024, APKMarker(name, v.Version), b.license, name)
			if b.built > 0 {
				fmt.Fprintf(&content, "t:%d\n", b.built)
			}
			content.WriteString("\n")
		}
	}
	body := apkGzipTar([]apkEntry{{name: "APKINDEX", body: content.String()}, {name: "DESCRIPTION", body: "conformance fixture\n"}}, true)
	signed := append(apkSignature(indexKey, body), body...)
	sum := sha256.Sum256(signed)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Length", fmt.Sprint(len(signed)))
	_, _ = w.Write(signed)
}

type apkEntry struct{ name, body string }

// apkGzipTar writes entries as one gzip member holding a tar; a tar left open
// (end blocks omitted) is how segments that more follow are written.
func apkGzipTar(entries []apkEntry, closeTar bool) []byte {
	var buf bytes.Buffer
	// Stored, so a test can read the index text in the body.
	zw, _ := gzip.NewWriterLevel(&buf, gzip.NoCompression)
	tw := tar.NewWriter(zw)
	for _, e := range entries {
		if strings.HasSuffix(e.name, "/") {
			_ = tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: e.name, Mode: 0o755, ModTime: time.Unix(0, 0)})
			continue
		}
		h := &tar.Header{Typeflag: tar.TypeReg, Name: e.name, Mode: 0o644, Size: int64(len(e.body)), ModTime: time.Unix(0, 0)}
		if !strings.HasPrefix(e.name, ".") && !strings.HasPrefix(e.name, "APKINDEX") && e.name != "DESCRIPTION" {
			// apk refuses to extract a file without its embedded checksum.
			sum := sha1.Sum([]byte(e.body)) //nolint:gosec // see the import
			h.PAXRecords = map[string]string{"APK-TOOLS.checksum.SHA1": hex.EncodeToString(sum[:])}
		}
		_ = tw.WriteHeader(h)
		_, _ = tw.Write([]byte(e.body))
	}
	if closeTar {
		_ = tw.Close()
	} else {
		_ = tw.Flush()
	}
	_ = zw.Close()
	return buf.Bytes()
}

// apkSignature is the signature segment over signed, or nothing for no key.
func apkSignature(key *rsa.PrivateKey, signed []byte) []byte {
	if key == nil {
		return nil
	}
	sum := sha256.Sum256(signed)
	sig, err := rsa.SignPKCS1v15(nil, key, crypto.SHA256, sum[:])
	if err != nil {
		panic(err)
	}
	return apkGzipTar([]apkEntry{{name: ".SIGN.RSA256." + APKKeyName, body: string(sig)}}, false)
}

// apkBuild builds a package: an optional signature segment, a control segment
// and a data segment holding the marker.
func apkBuild(name, version, license string, builddate int64, size int, key *rsa.PrivateKey) *apkBuilt {
	return apkBuildMarked(name, version, license, builddate, size, key, APKMarker(name, version))
}

// APKPublishedPackage builds an unsigned package of name at version whose file
// holds marker, for a scenario to upload to a hosted registry.
func APKPublishedPackage(name, version, marker string) []byte {
	return apkBuildMarked(name, version, "MIT", 0, 0, nil, marker).file
}

func apkBuildMarked(name, version, license string, builddate int64, size int, key *rsa.PrivateKey, marker string) *apkBuilt {
	dir := "opt/conformance/" + name + "/"
	data := []apkEntry{{name: "opt/"}, {name: "opt/conformance/"}, {name: dir}, {name: dir + "marker.txt", body: marker}}
	total := len(marker)
	if size > 0 {
		data = append(data, apkEntry{name: dir + "payload.dat", body: payload(name, size)})
		total += size
	}
	dat := apkGzipTar(data, true)
	dsum := sha256.Sum256(dat)
	var info strings.Builder
	fmt.Fprintf(&info, "# Generated by abuild\npkgname = %s\npkgver = %s\npkgdesc = %s\nurl = https://example.test\n", name, version, marker)
	if builddate > 0 {
		fmt.Fprintf(&info, "builddate = %d\n", builddate)
	}
	fmt.Fprintf(&info, "packager = Conformance <conformance@example.test>\nsize = %d\narch = %s\norigin = %s\nlicense = %s\ndatahash = %s\n",
		total, APKArch, name, license, hex.EncodeToString(dsum[:]))
	control := apkGzipTar([]apkEntry{{name: ".PKGINFO", body: info.String()}}, false)
	file := append(append(apkSignature(key, control), control...), dat...)
	return &apkBuilt{file: file, control: control, built: builddate, name: name, version: version, license: license}
}
