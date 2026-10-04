package apthosted_test

import (
	"bytes"
	"compress/gzip"
	"crypto/sha512"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ulikunitz/xz"
)

func sha512Hex(b []byte) string {
	sum := sha512.Sum512(b)
	return hex.EncodeToString(sum[:])
}

// requestWith sends a repository request with extra headers.
func (e *env) requestWith(method, path, token string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if token != "" {
		req.SetBasicAuth("token", token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return serve(e.router, req)
}

func TestServe_ReleaseIndexesAndByHashAgree(t *testing.T) {
	e := newEnv(t)
	d := deb{name: "hello", version: "1.0-1", arch: "amd64"}
	e.publish(t, e.hosted, "stable", d)
	e.publish(t, e.hosted, "stable", deb{name: "tools", version: "2.0", arch: "arm64"})
	e.publish(t, e.hosted, "stable", deb{name: "docs", version: "1.0", arch: "all"})

	release := e.readFile(t, "/apt/corp/dists/stable/Release")
	text := string(release)
	if field(text, "Suite") != "stable" || field(text, "Codename") != "stable" || field(text, "Origin") != "corp" || field(text, "Label") != "corp" ||
		field(text, "Architectures") != "amd64 arm64" || field(text, "Components") != "main" || field(text, "Acquire-By-Hash") != "yes" {
		t.Fatalf("Release:\n%s", text)
	}
	date, err := time.Parse("Mon, 02 Jan 2006 15:04:05 MST", field(text, "Date"))
	if err != nil {
		t.Fatalf("Date %q: %v", field(text, "Date"), err)
	}
	if date.After(e.now().Add(10*time.Second)) || field(text, "Valid-Until") != "" {
		t.Errorf("Date = %v, Valid-Until = %q", date, field(text, "Valid-Until"))
	}

	// Every file the Release lists, under both hashes, serves exactly those
	// bytes at its plain path and by hash.
	for _, section := range []string{"SHA256", "SHA512"} {
		_, rest, _ := strings.Cut(text, "\n"+section+":\n")
		count := 0
		for _, line := range strings.Split(rest, "\n") {
			fields := strings.Fields(line)
			if len(fields) != 3 {
				break
			}
			hash, size, path := fields[0], fields[1], fields[2]
			count++
			body := e.readFile(t, "/apt/corp/dists/stable/"+path)
			if strconv.Itoa(len(body)) != size {
				t.Errorf("%s: size %d, Release says %s", path, len(body), size)
			}
			sum := sha256Hex(body)
			if section == "SHA512" {
				sum = sha512Hex(body)
			}
			if sum != hash {
				t.Errorf("%s: %s %s, Release says %s", path, section, sum, hash)
			}
			dir := path[:strings.LastIndex(path, "/")]
			byHash := e.readFile(t, "/apt/corp/dists/stable/"+dir+"/by-hash/"+section+"/"+hash)
			if !bytes.Equal(byHash, body) {
				t.Errorf("%s: by-hash/%s differs from the plain path", path, section)
			}
		}
		if count != 6 {
			t.Errorf("%s lists %d files, want 6 (Packages, .gz and .xz for amd64 and arm64)", section, count)
		}
	}

	// The compressed forms decompress to the plain index, and the all package
	// is in the index of every architecture.
	plain := e.readFile(t, "/apt/corp/dists/stable/main/binary-amd64/Packages")
	zr, err := gzip.NewReader(bytes.NewReader(e.readFile(t, "/apt/corp/dists/stable/main/binary-amd64/Packages.gz")))
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := io.ReadAll(zr); !bytes.Equal(got, plain) {
		t.Error("Packages.gz differs from Packages")
	}
	xr, err := xz.NewReader(bytes.NewReader(e.readFile(t, "/apt/corp/dists/stable/main/binary-amd64/Packages.xz")))
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := io.ReadAll(xr); !bytes.Equal(got, plain) {
		t.Error("Packages.xz differs from Packages")
	}
	for arch, want := range map[string][]string{"amd64": {"hello", "docs"}, "arm64": {"tools", "docs"}} {
		index := string(e.readFile(t, "/apt/corp/dists/stable/main/binary-"+arch+"/Packages"))
		for _, name := range want {
			if !strings.Contains(index, "Package: "+name+"\n") {
				t.Errorf("%s index lacks %s:\n%s", arch, name, index)
			}
		}
		if strings.Count(index, "Package: ") != len(want) {
			t.Errorf("%s index lists other packages:\n%s", arch, index)
		}
	}

	// A stanza locates the file, which is served byte for byte.
	index := string(plain)
	stanza := index[strings.Index(index, "Package: hello"):]
	if field(stanza, "Filename") != "pool/h/hello/hello_1.0-1_amd64.deb" || field(stanza, "SHA256") != sha256Hex(d.bytes()) ||
		field(stanza, "SHA512") != sha512Hex(d.bytes()) || field(stanza, "Size") != strconv.Itoa(len(d.bytes())) {
		t.Fatalf("stanza:\n%s", stanza)
	}
	if got := e.readFile(t, "/apt/corp/"+field(stanza, "Filename")); !bytes.Equal(got, d.bytes()) {
		t.Error("the served .deb differs from the upload")
	}
}

func TestServe_ContentTypesValidatorsHeadAndRange(t *testing.T) {
	e := newEnv(t)
	d := deb{name: "hello", version: "1.0", arch: "amd64"}
	e.publish(t, e.hosted, "stable", d)
	pool := "/apt/corp/pool/h/hello/hello_1.0_amd64.deb"
	data := d.bytes()

	rec := e.getMember(pool)
	requireStatus(t, rec, http.StatusOK)
	if rec.Header().Get("Content-Type") != "application/vnd.debian.binary-package" || rec.Header().Get("ETag") != `"`+sha256Hex(data)+`"` ||
		rec.Header().Get("Content-Length") != strconv.Itoa(len(data)) || rec.Header().Get("Accept-Ranges") != "bytes" {
		t.Errorf("headers = %v", rec.Header())
	}

	// HEAD answers the length without a body.
	head := e.requestWith(http.MethodHead, pool, tokenMember, nil)
	requireStatus(t, head, http.StatusOK)
	if head.Body.Len() != 0 || head.Header().Get("Content-Length") != strconv.Itoa(len(data)) {
		t.Errorf("HEAD body = %d bytes, Content-Length = %q", head.Body.Len(), head.Header().Get("Content-Length"))
	}
	// A conditional request is answered from the row.
	requireStatus(t, e.requestWith(http.MethodGet, pool, tokenMember, map[string]string{"If-None-Match": `"` + sha256Hex(data) + `"`}), http.StatusNotModified)
	requireStatus(t, e.requestWith(http.MethodGet, pool, tokenMember, map[string]string{"If-None-Match": `"other"`}), http.StatusOK)
	// A range is cut from the file.
	part := e.requestWith(http.MethodGet, pool, tokenMember, map[string]string{"Range": "bytes=8-23"})
	requireStatus(t, part, http.StatusPartialContent)
	if !bytes.Equal(part.Body.Bytes(), data[8:24]) || part.Header().Get("Content-Range") != "bytes 8-23/"+strconv.Itoa(len(data)) {
		t.Errorf("range = %q %q", part.Body.Bytes(), part.Header().Get("Content-Range"))
	}

	// Index files and Release carry validators too.
	for _, path := range []string{"/apt/corp/dists/stable/Release", "/apt/corp/dists/stable/main/binary-amd64/Packages.xz"} {
		first := e.getMember(path)
		requireStatus(t, first, http.StatusOK)
		etag := first.Header().Get("ETag")
		if etag == "" {
			t.Fatalf("%s has no ETag", path)
		}
		requireStatus(t, e.requestWith(http.MethodGet, path, tokenMember, map[string]string{"If-None-Match": etag}), http.StatusNotModified)
		h := e.requestWith(http.MethodHead, path, tokenMember, nil)
		requireStatus(t, h, http.StatusOK)
		if h.Body.Len() != 0 || h.Header().Get("Content-Length") != strconv.Itoa(first.Body.Len()) {
			t.Errorf("%s: HEAD body %d bytes, Content-Length %q, want %d", path, h.Body.Len(), h.Header().Get("Content-Length"), first.Body.Len())
		}
	}
	xzPart := e.requestWith(http.MethodGet, "/apt/corp/dists/stable/main/binary-amd64/Packages.xz", tokenMember, map[string]string{"Range": "bytes=0-5"})
	requireStatus(t, xzPart, http.StatusPartialContent)
	if xzPart.Header().Get("Content-Type") != "application/x-xz" || xzPart.Body.Len() != 6 {
		t.Errorf("range of an index: %q, %d bytes", xzPart.Header().Get("Content-Type"), xzPart.Body.Len())
	}
	if got := e.getMember("/apt/corp/dists/stable/main/binary-amd64/Packages.gz").Header().Get("Content-Type"); got != "application/gzip" {
		t.Errorf("Packages.gz content type = %q", got)
	}
}

func TestServe_UnknownPathsAreNotFoundAndNothingFallsThrough(t *testing.T) {
	e := newEnv(t)
	e.publish(t, e.hosted, "stable", deb{name: "hello", version: "1.0", arch: "amd64"})
	hits := e.upstreamHits.Load()

	for _, path := range []string{
		"/apt/corp/dists/unknown/Release",
		"/apt/corp/dists/stable/Release.bz2",
		"/apt/corp/dists/stable/main/binary-amd64/Packages.bz2",
		"/apt/corp/dists/stable/main/binary-s390x/Packages", // not declared
		"/apt/corp/dists/stable/by-hash/SHA256/" + strings.Repeat("0", 64),
		"/apt/corp/dists/stable/main/binary-amd64/by-hash/SHA256/" + strings.Repeat("0", 64),
		"/apt/corp/dists/stable/main/binary-amd64/by-hash/MD5Sum/" + strings.Repeat("0", 32),
		"/apt/corp/dists/stable/main/binary-amd64/by-hash/SHA256/NOTHEX",
		// Binary only: no sources, no installer indexes.
		"/apt/corp/dists/stable/main/source/Sources",
		"/apt/corp/dists/stable/main/source/Sources.xz",
		"/apt/corp/dists/stable/main/debian-installer/binary-amd64/Packages",
		"/apt/corp/pool/h/hello/hello_1.0.dsc",
		"/apt/corp/pool/h/hello/hello_1.0.orig.tar.gz",
		"/apt/corp/pool/h/hello/hello_1.0_amd64.udeb",
		"/apt/corp/pool/h/hello/hello_2.0_amd64.deb", // not published
		"/apt/corp/pool/x/hello/hello_1.0_amd64.deb", // the wrong pool directory
		"/apt/corp/pool/h/other/hello_1.0_amd64.deb", // the wrong package directory
		"/apt/corp/pool/h/hello/hello_1.0_arm64.deb", // another architecture
		"/apt/corp/pool/h/hello/hello-1.0-amd64.deb", // not a pool file name
		"/apt/corp/key.pgp",                          // no key is registered
		"/apt/corp/InRelease",
		"/apt/corp/Packages",
	} {
		if rec := e.getMember(path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404 (%s)", path, rec.Code, rec.Body.String())
		}
	}
	if e.upstreamHits.Load() != hits {
		t.Error("a hosted miss reached an upstream")
	}
}

func TestServe_AuthenticationAndTenantIsolation(t *testing.T) {
	e := newEnv(t)
	e.publish(t, e.hosted, "stable", deb{name: "hello", version: "1.0", arch: "amd64"})

	// Without a token the answer is a Basic challenge, which is what makes apt
	// send the credentials of its auth.conf.
	rec := e.get("/apt/corp/dists/stable/Release", "")
	requireStatus(t, rec, http.StatusUnauthorized)
	if got := rec.Header().Get("WWW-Authenticate"); !strings.HasPrefix(got, "Basic") {
		t.Errorf("WWW-Authenticate = %q", got)
	}
	requireStatus(t, e.get("/apt/corp/dists/stable/Release", "wrong"), http.StatusUnauthorized)
	// A read-only member reads.
	requireStatus(t, e.get("/apt/corp/dists/stable/Release", tokenReader), http.StatusOK)

	// The other tenant has a registry of the same slug: it is its own, and
	// empty, and our packages are not there.
	requireStatus(t, e.get("/apt/corp/dists/stable/Release", tokenOther), http.StatusNotFound)
	requireStatus(t, e.get("/apt/corp/pool/h/hello/hello_1.0_amd64.deb", tokenOther), http.StatusNotFound)
	// A slug that is nobody's.
	requireStatus(t, e.getMember("/apt/nothing/dists/stable/Release"), http.StatusNotFound)
	// The same package in the other tenant's registry is independent.
	other := uploadRequest(t, tokenOther, e.adminPath(e.otherHosted, "/apt-packages"), uploadForm{data: deb{name: "hello", version: "1.0", arch: "amd64"}.bytes(), suite: "stable"})
	other.Header.Set("Authorization", "Bearer "+tokenOther)
	requireStatus(t, serve(e.router, other), http.StatusCreated)
	requireStatus(t, e.get("/apt/corp/pool/h/hello/hello_1.0_amd64.deb", tokenOther), http.StatusOK)

	// A removed registry is a 404.
	if _, err := e.regs.Remove(t.Context(), e.tenant, e.hosted.ID); err != nil {
		t.Fatalf("remove registry: %v", err)
	}
	requireStatus(t, e.getMember("/apt/corp/dists/stable/Release"), http.StatusNotFound)
}

func TestServe_KeyIsTheRegisteredPublicKey(t *testing.T) {
	e := newEnv(t)
	s := newSigner(t)
	e.registerKeys(t, e.hosted, s.public(t))
	rec := e.getMember("/apt/corp/key.pgp")
	requireStatus(t, rec, http.StatusOK)
	if !strings.HasPrefix(rec.Body.String(), "-----BEGIN PGP PUBLIC KEY BLOCK-----") || rec.Header().Get("Content-Type") != "application/pgp-keys" {
		t.Errorf("key.pgp = %q (%s)", rec.Body.String(), rec.Header().Get("Content-Type"))
	}
}

func TestServe_ASupersededVersionKeepsItsFileUntilNothingNeedsIt(t *testing.T) {
	e := newEnv(t)
	oldDeb := deb{name: "hello", version: "1.0-1", arch: "amd64"}
	e.publish(t, e.hosted, "stable", oldDeb)
	oldRelease := e.readFile(t, "/apt/corp/dists/stable/Release")
	oldPackages := e.readFile(t, "/apt/corp/dists/stable/main/binary-amd64/Packages.xz")
	oldHash := sha256Hex(oldPackages)

	rec := e.upload(t, e.hosted, uploadForm{data: deb{name: "hello", version: "1.1-1", arch: "amd64"}.bytes(), suite: "stable"})
	requireStatus(t, rec, http.StatusCreated)
	if sup, _ := decode(t, rec)["superseded"].([]any); len(sup) != 1 || sup[0] != "1.0-1" {
		t.Fatalf("superseded = %v", decode(t, rec)["superseded"])
	}

	// The new index lists only the new version...
	packages := string(e.readFile(t, "/apt/corp/dists/stable/main/binary-amd64/Packages"))
	if !strings.Contains(packages, "Version: 1.1-1") || strings.Contains(packages, "Version: 1.0-1") {
		t.Errorf("index:\n%s", packages)
	}
	// ...but a client that still has the old index finds the old file...
	if got := e.readFile(t, "/apt/corp/pool/h/hello/hello_1.0-1_amd64.deb"); !bytes.Equal(got, oldDeb.bytes()) {
		t.Error("the superseded .deb is not served as uploaded")
	}
	// ...and the index the old Release named, by hash.
	if got := e.readFile(t, "/apt/corp/dists/stable/main/binary-amd64/by-hash/SHA256/"+oldHash); !bytes.Equal(got, oldPackages) {
		t.Error("the previous snapshot's index is not available by hash")
	}
	// The new Release is newer than the old one.
	newRelease := e.readFile(t, "/apt/corp/dists/stable/Release")
	oldDate, _ := time.Parse("Mon, 02 Jan 2006 15:04:05 MST", field(string(oldRelease), "Date"))
	newDate, _ := time.Parse("Mon, 02 Jan 2006 15:04:05 MST", field(string(newRelease), "Date"))
	if !newDate.After(oldDate) {
		t.Errorf("Date %v is not after %v", newDate, oldDate)
	}
}

func TestServe_ByHashKeepsOnlyTheLastFewSnapshots(t *testing.T) {
	e := newEnv(t)
	var hashes []string
	for i := range 6 {
		e.publish(t, e.hosted, "stable", deb{name: "hello", version: "1." + strconv.Itoa(i), arch: "amd64"})
		hashes = append(hashes, sha256Hex(e.readFile(t, "/apt/corp/dists/stable/main/binary-amd64/Packages.xz")))
	}
	byHash := func(h string) int {
		return e.getMember("/apt/corp/dists/stable/main/binary-amd64/by-hash/SHA256/" + h).Code
	}
	// The active snapshot and the three before it answer; older ones do not.
	for i, h := range hashes {
		want := http.StatusNotFound
		if i >= len(hashes)-4 {
			want = http.StatusOK
		}
		if got := byHash(h); got != want {
			t.Errorf("snapshot %d by hash = %d, want %d", i+1, got, want)
		}
	}
}

func TestServe_ADateIsAlwaysLaterThanThePreviousOne(t *testing.T) {
	e := newEnv(t)
	// The clock does not move between the uploads, yet each Release is newer.
	var dates []time.Time
	for i := range 3 {
		e.publish(t, e.hosted, "stable", deb{name: "hello", version: "1." + strconv.Itoa(i), arch: "amd64"})
		d, err := time.Parse("Mon, 02 Jan 2006 15:04:05 MST", field(string(e.readFile(t, "/apt/corp/dists/stable/Release")), "Date"))
		if err != nil {
			t.Fatal(err)
		}
		dates = append(dates, d)
	}
	if !dates[1].After(dates[0]) || !dates[2].After(dates[1]) {
		t.Fatalf("dates = %v", dates)
	}
}

// A client asks for a Release with If-Modified-Since set to the last one it
// saw. Two changes within one second must not read as "not modified", so the
// Last-Modified of a snapshot is its Release Date, which only grows.
func TestServe_AChangeWithinTheSameSecondIsNotTakenForNotModified(t *testing.T) {
	e := newEnv(t)
	e.publish(t, e.hosted, "stable", hello("1.0"))
	first := e.getMember("/apt/corp/dists/stable/Release")
	requireStatus(t, first, http.StatusOK)
	modified := first.Header().Get("Last-Modified")
	date := mustDate(t, field(first.Body.String(), "Date"))
	if lm, err := http.ParseTime(modified); err != nil || !lm.Equal(date) {
		t.Fatalf("Last-Modified = %q, want the Release Date %v", modified, date)
	}
	requireStatus(t, e.requestWith(http.MethodGet, "/apt/corp/dists/stable/Release", tokenMember, map[string]string{"If-Modified-Since": modified}), http.StatusNotModified)

	// The clock has not moved, so this change is in the same second.
	e.publish(t, e.hosted, "stable", hello("1.1"))
	second := e.requestWith(http.MethodGet, "/apt/corp/dists/stable/Release", tokenMember, map[string]string{"If-Modified-Since": modified})
	requireStatus(t, second, http.StatusOK)
	if second.Header().Get("Last-Modified") == modified {
		t.Error("the changed Release has the old Last-Modified")
	}
}

func TestServe_AMirrorIsServedFromItsRegistryAndHostedNeverReachesIt(t *testing.T) {
	e := newEnv(t)
	rec := e.getMember("/apt/debian/dists/stable/InRelease")
	requireStatus(t, rec, http.StatusOK)
	if rec.Body.String() != "Suite: stable\n" {
		t.Errorf("mirror InRelease = %q", rec.Body.String())
	}
	requireStatus(t, e.getMember("/apt/debian/pool/main/u/up/up_1.0_amd64.deb"), http.StatusOK)
	requireStatus(t, e.getMember("/apt/debian/dists/nothing/InRelease"), http.StatusNotFound)
	hits := e.upstreamHits.Load()
	if hits < 2 {
		t.Fatalf("upstream hits = %d", hits)
	}
	// A hosted registry's miss is a 404 and never reaches the mirror.
	requireStatus(t, e.getMember("/apt/corp/dists/stable/InRelease"), http.StatusNotFound)
	if e.upstreamHits.Load() != hits {
		t.Error("a hosted miss reached the mirror's upstream")
	}
	// The mirror's files are cached under the mirror registry's own prefix.
	var found bool
	page, err := e.blobs.ListPrefix(t.Context(), e.mirror.ID+"/", "", 100)
	if err == nil && len(page.Objects) > 0 {
		found = true
	}
	if !found {
		t.Error("nothing is cached under the mirror registry's prefix")
	}
}
