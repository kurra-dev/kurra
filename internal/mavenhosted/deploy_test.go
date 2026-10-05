package mavenhosted_test

import (
	"crypto/md5"  //nolint:gosec // verifying the checksum sidecars Maven defines, not doing anything security-sensitive
	"crypto/sha1" //nolint:gosec // ditto
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/xml"
	"net/http"
	"strings"
	"testing"
	"time"
)

// sums returns the four checksum sidecar values of body.
func sums(body []byte) (sum1, sumMD5, sum256, sum512 string) {
	s1 := sha1.Sum(body) //nolint:gosec // see the crypto/sha1 import comment
	m5 := md5.Sum(body)  //nolint:gosec // ditto
	s256 := sha256.Sum256(body)
	s512 := sha512.Sum512(body)
	return hex.EncodeToString(s1[:]), hex.EncodeToString(m5[:]), hex.EncodeToString(s256[:]), hex.EncodeToString(s512[:])
}

// metadataXML is the shape of the generated documents the tests read back.
type metadataXML struct {
	GroupID    string `xml:"groupId"`
	ArtifactID string `xml:"artifactId"`
	Version    string `xml:"version"`
	Versioning struct {
		Latest   string   `xml:"latest"`
		Release  string   `xml:"release"`
		Versions []string `xml:"versions>version"`
		Snapshot struct {
			Timestamp   string `xml:"timestamp"`
			BuildNumber int    `xml:"buildNumber"`
		} `xml:"snapshot"`
		LastUpdated      string `xml:"lastUpdated"`
		SnapshotVersions []struct {
			Classifier string `xml:"classifier"`
			Extension  string `xml:"extension"`
			Value      string `xml:"value"`
			Updated    string `xml:"updated"`
		} `xml:"snapshotVersions>snapshotVersion"`
	} `xml:"versioning"`
	Plugins []struct {
		Name       string `xml:"name"`
		Prefix     string `xml:"prefix"`
		ArtifactID string `xml:"artifactId"`
	} `xml:"plugins>plugin"`
}

func readMetadata(t *testing.T, router http.Handler, path string) metadataXML {
	t.Helper()
	rec := get(router, hostedURL+"/"+path)
	requireStatus(t, rec, http.StatusOK)
	var doc metadataXML
	if err := xml.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("metadata at %s is not XML: %v\n%s", path, err, rec.Body.String())
	}
	return doc
}

// mvn deploy of a release: the pom first, then the jar, each followed by its
// checksums, and the artifact-level metadata last. Nothing is served until the
// metadata commits the version, then everything is.
func TestDeploy_ReleaseIsStagedUntilTheMetadataCommitsIt(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		pom, jar := []byte("<project>1.0.0</project>"), []byte("jar-bytes")
		pomPath, jarPath := filePath("1.0.0", "billing-1.0.0.pom"), filePath("1.0.0", "billing-1.0.0.jar")

		// Before the first deploy Maven asks for the metadata and gets a 404.
		requireStatus(t, get(router, hostedURL+"/"+gaDir+"maven-metadata.xml"), http.StatusNotFound)

		mustPut(t, router, pomPath, pom)
		s1, _, _, _ := sums(pom)
		mustPut(t, router, pomPath+".sha1", []byte(s1))
		mustPut(t, router, jarPath, jar)
		s1, m5, _, _ := sums(jar)
		mustPut(t, router, jarPath+".sha1", []byte(s1))
		mustPut(t, router, jarPath+".md5", []byte(m5))

		for _, path := range []string{pomPath, jarPath, pomPath + ".sha1", gaDir + "maven-metadata.xml"} {
			requireStatus(t, get(router, hostedURL+"/"+path), http.StatusNotFound)
			requireStatus(t, request(router, http.MethodHead, hostedURL+"/"+path, tokenA, nil, nil), http.StatusNotFound)
		}

		rec := put(router, hostedURL+"/"+gaDir+"maven-metadata.xml", tokenA, artifactMetadata("1.0.0"))
		requireStatus(t, rec, http.StatusCreated)
		if !strings.Contains(rec.Body.String(), "available: 1.0.0") {
			t.Errorf("metadata PUT body = %q, want it to name the available version", rec.Body.String())
		}
		mustPut(t, router, gaDir+"maven-metadata.xml.sha1", []byte("0000000000000000000000000000000000000000"))

		rec = get(router, hostedURL+"/"+jarPath)
		requireStatus(t, rec, http.StatusOK)
		if rec.Body.String() != string(jar) {
			t.Fatalf("jar body = %q", rec.Body.String())
		}
		if got := rec.Header().Get("Content-Type"); got != "application/java-archive" {
			t.Errorf("jar Content-Type = %q", got)
		}
		requireStatus(t, get(router, hostedURL+"/"+pomPath), http.StatusOK)
	})
}

// The digests are the ones kurra computed: served as sidecars, as x-checksum
// headers, and as an ETag that answers a conditional GET with 304.
func TestServe_ChecksumsHeadersAndConditionalGet(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		deployRelease(t, router, "1.0.0")
		jarPath := hostedURL + "/" + filePath("1.0.0", "billing-1.0.0.jar")
		want1, wantMD5, want256, want512 := sums([]byte("jar-1.0.0"))

		for ext, want := range map[string]string{".sha1": want1, ".md5": wantMD5, ".sha256": want256, ".sha512": want512} {
			rec := get(router, jarPath+ext)
			requireStatus(t, rec, http.StatusOK)
			if rec.Body.String() != want {
				t.Errorf("%s body = %q, want %q", ext, rec.Body.String(), want)
			}
			if got := rec.Header().Get("Content-Type"); got != "text/plain" {
				t.Errorf("%s Content-Type = %q", ext, got)
			}
		}

		rec := get(router, jarPath)
		requireStatus(t, rec, http.StatusOK)
		for header, want := range map[string]string{
			"x-checksum-sha1": want1, "x-checksum-md5": wantMD5, "x-checksum-sha256": want256, "x-checksum-sha512": want512,
			"ETag": `"` + want256 + `"`, "Content-Length": "9",
		} {
			if got := rec.Header().Get(header); got != want {
				t.Errorf("%s = %q, want %q", header, got, want)
			}
		}

		head := request(router, http.MethodHead, jarPath, tokenA, nil, nil)
		requireStatus(t, head, http.StatusOK)
		if head.Body.Len() != 0 || head.Header().Get("Content-Length") != "9" || head.Header().Get("x-checksum-sha1") != want1 {
			t.Errorf("HEAD: body %d bytes, headers %v", head.Body.Len(), head.Header())
		}
		headSum := request(router, http.MethodHead, jarPath+".sha1", tokenA, nil, nil)
		if headSum.Code != http.StatusOK || headSum.Header().Get("Content-Length") != "40" {
			t.Errorf("HEAD of a checksum: %d %v", headSum.Code, headSum.Header())
		}

		cond := request(router, http.MethodGet, jarPath, tokenA, nil, http.Header{"If-None-Match": {`"` + want256 + `"`}})
		requireStatus(t, cond, http.StatusNotModified)
		if cond.Body.Len() != 0 {
			t.Error("a 304 carries a body")
		}
	})
}

// Generated metadata: versions in Maven's version order, latest including
// snapshots and release excluding them, lastUpdated in the metadata format and
// moving forward with every change, and checksums of the document served to
// match it.
func TestMetadata_GeneratedFromReadyVersions(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		var lastUpdated string
		for _, v := range []string{"1.10.0", "1.2.0", "2.0.0-rc1"} {
			deployRelease(t, router, v)
			doc := readMetadata(t, router, gaDir+"maven-metadata.xml")
			if doc.Versioning.LastUpdated <= lastUpdated || len(doc.Versioning.LastUpdated) != 14 {
				t.Fatalf("lastUpdated = %q after %s, want a 14 digit time later than %q", doc.Versioning.LastUpdated, v, lastUpdated)
			}
			lastUpdated = doc.Versioning.LastUpdated
		}
		doc := readMetadata(t, router, gaDir+"maven-metadata.xml")
		if got := strings.Join(doc.Versioning.Versions, ","); got != "1.2.0,1.10.0,2.0.0-rc1" {
			t.Fatalf("versions = %s, want them in Maven's version order", got)
		}
		if doc.GroupID != groupID || doc.ArtifactID != artifact || doc.Versioning.Latest != "2.0.0-rc1" || doc.Versioning.Release != "2.0.0-rc1" {
			t.Fatalf("metadata = %+v", doc)
		}

		// A snapshot is latest but never release.
		mustPut(t, router, filePath("2.0.0-SNAPSHOT", "billing-2.0.0-SNAPSHOT.jar"), []byte("snap"))
		mustPut(t, router, filePath("2.0.0-SNAPSHOT", "billing-2.0.0-SNAPSHOT.pom"), []byte("<project/>"))
		mustPut(t, router, gaDir+"maven-metadata.xml", artifactMetadata("1.10.0", "2.0.0-rc1", "2.0.0-SNAPSHOT"))
		doc = readMetadata(t, router, gaDir+"maven-metadata.xml")
		if got := strings.Join(doc.Versioning.Versions, ","); got != "1.2.0,1.10.0,2.0.0-rc1,2.0.0-SNAPSHOT" || doc.Versioning.Release != "2.0.0-rc1" {
			t.Fatalf("versions = %s, release = %s; latest must include the snapshot, release must not", got, doc.Versioning.Release)
		}
		if doc.Versioning.Latest != "2.0.0-SNAPSHOT" {
			t.Fatalf("latest = %s", doc.Versioning.Latest)
		}

		// The sidecars and headers describe the document served.
		path := hostedURL + "/" + gaDir + "maven-metadata.xml"
		body := get(router, path)
		s1, m5, s256, s512 := sums(body.Body.Bytes())
		for ext, want := range map[string]string{".sha1": s1, ".md5": m5, ".sha256": s256, ".sha512": s512} {
			if got := get(router, path+ext).Body.String(); got != want {
				t.Errorf("metadata%s = %q, want %q", ext, got, want)
			}
		}
		if body.Header().Get("x-checksum-sha1") != s1 || body.Header().Get("Content-Type") != "text/plain; charset=utf-8" || body.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("metadata headers: %v", body.Header())
		}
	})
}

// A client's own maven-metadata.xml is never stored or served: the document
// served is always the one kurra generates, whatever the client said.
func TestMetadata_ClientDocumentIsNeverServed(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		deployRelease(t, router, "1.0.0")
		mustPut(t, router, filePath("2.0.0", "billing-2.0.0.jar"), []byte("jar"))
		forged := artifactMetadata("1.0.0", "2.0.0", "9.9.9")
		mustPut(t, router, gaDir+"maven-metadata.xml", forged)
		doc := readMetadata(t, router, gaDir+"maven-metadata.xml")
		// 2.0.0 was deployed by this principal and listed: it is committed.
		// 9.9.9 has no files and is not invented.
		if got := strings.Join(doc.Versioning.Versions, ","); got != "1.0.0,2.0.0" {
			t.Fatalf("versions = %s", got)
		}
	})
}

// Gradle's maven-publish uploads the jar, pom and .module with all four
// checksums, then the metadata with its checksums.
func TestDeploy_GradleSequenceWithFourChecksums(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		files := map[string][]byte{
			"billing-1.0.0.jar":    []byte("jar"),
			"billing-1.0.0.pom":    []byte("<project/>"),
			"billing-1.0.0.module": []byte(`{"formatVersion":"1.1"}`),
		}
		for name, body := range files {
			path := filePath("1.0.0", name)
			mustPut(t, router, path, body)
			s1, m5, s256, s512 := sums(body)
			for ext, v := range map[string]string{".sha1": s1, ".md5": m5, ".sha256": s256, ".sha512": s512} {
				mustPut(t, router, path+ext, []byte(v))
			}
		}
		requireStatus(t, get(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.module")), http.StatusNotFound)
		meta := artifactMetadata("1.0.0")
		mustPut(t, router, gaDir+"maven-metadata.xml", meta)
		for ext := range map[string]bool{".sha1": true, ".md5": true, ".sha256": true, ".sha512": true} {
			mustPut(t, router, gaDir+"maven-metadata.xml"+ext, []byte("ignored"))
		}
		rec := get(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.module"))
		requireStatus(t, rec, http.StatusOK)
		if got := rec.Header().Get("Content-Type"); got != "application/json" {
			t.Errorf(".module Content-Type = %q", got)
		}
		requireStatus(t, get(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.module.sha512")), http.StatusOK)
	})
}

// A checksum sidecar is checked against the file it names and not stored.
func TestDeploy_ChecksumSidecars(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		path := filePath("1.0.0", "billing-1.0.0.jar")
		mustPut(t, router, path, []byte("jar"))
		s1, _, s256, _ := sums([]byte("jar"))

		mustPut(t, router, path+".sha1", []byte(s1))
		mustPut(t, router, path+".sha1", []byte(strings.ToUpper(s1)+"  billing-1.0.0.jar\n"))
		mustPut(t, router, path+".sha256", []byte(s256))

		rec := put(router, hostedURL+"/"+path+".sha1", tokenA, []byte(strings.Repeat("0", 40)))
		requireStatus(t, rec, http.StatusBadRequest)
		if !strings.Contains(rec.Body.String(), "does not match") {
			t.Errorf("body = %q", rec.Body.String())
		}
		for _, bad := range []string{"", "xyz", strings.Repeat("a", 39), strings.Repeat("g", 40)} {
			requireStatus(t, put(router, hostedURL+"/"+path+".sha1", tokenA, []byte(bad)), http.StatusBadRequest)
		}
		// A sidecar that arrives before its file cannot be checked.
		mustPut(t, router, filePath("1.0.0", "billing-1.0.0-sources.jar.sha1"), []byte(s1))
		requireStatus(t, put(router, hostedURL+"/"+path+".sha1", tokenA, make([]byte, 128<<10)), http.StatusRequestEntityTooLarge)
	})
}

// Re-running an interrupted deploy is safe: identical files succeed and change
// nothing, and the version commits.
func TestDeploy_RerunOfAnInterruptedDeploy(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		pomPath, jarPath := filePath("1.0.0", "billing-1.0.0.pom"), filePath("1.0.0", "billing-1.0.0.jar")
		// The first run died after the pom.
		mustPut(t, router, pomPath, []byte("<project/>"))
		requireStatus(t, get(router, hostedURL+"/"+pomPath), http.StatusNotFound)

		mustPut(t, router, pomPath, []byte("<project/>"))
		mustPut(t, router, jarPath, []byte("jar"))
		mustPut(t, router, gaDir+"maven-metadata.xml", artifactMetadata("1.0.0"))
		requireStatus(t, get(router, hostedURL+"/"+jarPath), http.StatusOK)

		// A second complete run changes nothing.
		mustPut(t, router, pomPath, []byte("<project/>"))
		mustPut(t, router, jarPath, []byte("jar"))
		mustPut(t, router, gaDir+"maven-metadata.xml", artifactMetadata("1.0.0"))
		if doc := readMetadata(t, router, gaDir+"maven-metadata.xml"); len(doc.Versioning.Versions) != 1 {
			t.Fatalf("versions = %v", doc.Versioning.Versions)
		}
	})
}

// A release that is available never changes: different bytes at a deployed
// path are a 409, the original stays, and a new file cannot be added.
func TestDeploy_PublishedFilesNeverChange(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		deployRelease(t, router, "1.0.0")
		jarPath := filePath("1.0.0", "billing-1.0.0.jar")

		rec := put(router, hostedURL+"/"+jarPath, tokenA, []byte("rebuilt"))
		requireStatus(t, rec, http.StatusConflict)
		if !strings.Contains(rec.Body.String(), "never changes") {
			t.Errorf("body = %q", rec.Body.String())
		}
		// Another principal gets the same answer, not a lease message.
		requireStatus(t, put(router, hostedURL+"/"+jarPath, tokenB, []byte("rebuilt")), http.StatusConflict)
		if got := get(router, hostedURL+"/"+jarPath).Body.String(); got != "jar-1.0.0" {
			t.Fatalf("the deployed file changed to %q", got)
		}
		// Identical bytes by anyone are a success.
		requireStatus(t, put(router, hostedURL+"/"+jarPath, tokenB, []byte("jar-1.0.0")), http.StatusCreated)

		// A new file cannot join an available version.
		sources := filePath("1.0.0", "billing-1.0.0-sources.jar")
		requireStatus(t, put(router, hostedURL+"/"+sources, tokenA, []byte("src")), http.StatusConflict)
		requireStatus(t, get(router, hostedURL+"/"+sources), http.StatusNotFound)
	})
}

// The principal that holds a staged version may replace its files, so a rebuilt
// re-run completes; another principal is refused while the lease holds.
func TestDeploy_WriterLease(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		pomPath, jarPath := filePath("1.0.0", "billing-1.0.0.pom"), filePath("1.0.0", "billing-1.0.0.jar")
		mustPut(t, router, pomPath, []byte("<project>first</project>"))

		rec := put(router, hostedURL+"/"+jarPath, tokenB, []byte("other"))
		requireStatus(t, rec, http.StatusConflict)
		if !strings.Contains(rec.Body.String(), "being deployed by another principal") || !strings.Contains(rec.Body.String(), "distinct token per pipeline") {
			t.Errorf("lease body = %q", rec.Body.String())
		}
		requireStatus(t, put(router, hostedURL+"/"+gaDir+"maven-metadata.xml", tokenB, artifactMetadata("1.0.0")), http.StatusConflict)

		// The holder rebuilt the pom: the staged file is replaced.
		mustPut(t, router, pomPath, []byte("<project>rebuilt</project>"))
		mustPut(t, router, jarPath, []byte("jar"))
		mustPut(t, router, gaDir+"maven-metadata.xml", artifactMetadata("1.0.0"))
		if got := get(router, hostedURL+"/"+pomPath).Body.String(); got != "<project>rebuilt</project>" {
			t.Fatalf("pom = %q, want the rebuilt one", got)
		}
	})
}

// After the lease expires another principal takes the version over; the
// previous holder's stale files are discarded.
func TestDeploy_ExpiredLeaseIsTakenOver(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.handler.LeaseTTL = 20 * time.Millisecond
		router := e.router()
		pomPath, jarPath := filePath("1.0.0", "billing-1.0.0.pom"), filePath("1.0.0", "billing-1.0.0.jar")
		mustPut(t, router, pomPath, []byte("<project>stale</project>"))
		time.Sleep(60 * time.Millisecond)

		requireStatus(t, put(router, hostedURL+"/"+jarPath, tokenB, []byte("jar")), http.StatusCreated)
		requireStatus(t, put(router, hostedURL+"/"+pomPath, tokenB, []byte("<project>b</project>")), http.StatusCreated)
		requireStatus(t, put(router, hostedURL+"/"+gaDir+"maven-metadata.xml", tokenB, artifactMetadata("1.0.0")), http.StatusCreated)
		if got := get(router, hostedURL+"/"+pomPath).Body.String(); got != "<project>b</project>" {
			t.Fatalf("pom = %q", got)
		}
		// The first principal no longer holds anything, and the version is closed.
		requireStatus(t, put(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0-sources.jar"), tokenA, []byte("x")), http.StatusConflict)
	})
}

// A version removed earlier, or tombstoned, is never deployed again: 409 even
// with identical bytes.
func TestDeploy_RemovedReleaseCannotBeDeployedAgain(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		deployRelease(t, router, "1.0.0")
		rec := adminRequest(router, http.MethodDelete, adminPackages(e)+"/com.acme/billing/1.0.0", tokenAdmin)
		requireStatus(t, rec, http.StatusNoContent)
		requireStatus(t, get(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.jar")), http.StatusNotFound)
		if _, ok := tryMetadata(router, gaDir+"maven-metadata.xml"); ok {
			t.Fatal("a removed version is listed")
		}

		rec = put(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.jar"), tokenA, []byte("jar-1.0.0"))
		requireStatus(t, rec, http.StatusConflict)
		if !strings.Contains(rec.Body.String(), "was removed") {
			t.Errorf("body = %q", rec.Body.String())
		}
		requireStatus(t, put(router, hostedURL+"/"+gaDir+"maven-metadata.xml", tokenA, artifactMetadata("1.0.0")), http.StatusCreated)
		requireStatus(t, get(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.pom")), http.StatusNotFound)

		// A tombstone written by another route has the same effect.
		e.tombstone(groupID, artifact, "3.0.0")
		requireStatus(t, put(router, hostedURL+"/"+filePath("3.0.0", "billing-3.0.0.jar"), tokenA, []byte("x")), http.StatusConflict)
		requireStatus(t, get(router, hostedURL+"/"+gaDir+"3.0.0/billing-3.0.0.jar"), http.StatusNotFound)

		// 1.0.1 is free.
		deployRelease(t, router, "1.0.1")
	})
}

func tryMetadata(router http.Handler, path string) (metadataXML, bool) {
	rec := get(router, hostedURL+"/"+path)
	if rec.Code != http.StatusOK {
		return metadataXML{}, false
	}
	var doc metadataXML
	_ = xml.Unmarshal(rec.Body.Bytes(), &doc)
	return doc, len(doc.Versioning.Versions) > 0
}

// The removal route needs registries:admin on the tenant; a mirror registry and
// an unknown registry are refused.
func TestAdminRemoval_Authorization(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		deployRelease(t, router, "1.0.0")
		path := adminPackages(e) + "/com.acme/billing/1.0.0"

		requireStatus(t, adminRequest(router, http.MethodDelete, path, tokenReader), http.StatusForbidden)
		requireStatus(t, adminRequest(router, http.MethodDelete, path, tokenOther), http.StatusForbidden)
		requireStatus(t, adminRequest(router, http.MethodDelete, strings.Replace(path, e.hosted, e.mirror, 1), tokenAdmin), http.StatusConflict)
		requireStatus(t, adminRequest(router, http.MethodDelete, strings.Replace(path, e.hosted, "00000000-0000-0000-0000-0000000000ff", 1), tokenAdmin), http.StatusNotFound)
		requireStatus(t, adminRequest(router, http.MethodDelete, adminPackages(e)+"/com.acme/billing/9.9.9", tokenAdmin), http.StatusNotFound)
		requireStatus(t, get(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.jar")), http.StatusOK)
		requireStatus(t, adminRequest(router, http.MethodDelete, path, tokenAdmin), http.StatusNoContent)
		requireStatus(t, adminRequest(router, http.MethodDelete, path, tokenAdmin), http.StatusNotFound)
	})
}

// Removal needs maven:delete, which deploying does not imply; restore and
// promote stay registries:admin.
func TestAdminRemoval_NeedsMavenDelete(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	deployRelease(t, router, "1.0.0")
	path := adminPackages(e) + "/com.acme/billing/1.0.0"

	requireStatus(t, adminRequest(router, http.MethodDelete, path, tokenA), http.StatusForbidden)
	requireStatus(t, adminRequest(router, http.MethodDelete, path, tokenDeleter), http.StatusNoContent)
	requireStatus(t, adminRequest(router, http.MethodPost, path+":restore", tokenDeleter), http.StatusForbidden)
	requireStatus(t, adminRequest(router, http.MethodPost, path+":restore", tokenAdmin), http.StatusOK)
	requireStatus(t, adminRequest(router, http.MethodPost, path+":promote", tokenDeleter), http.StatusForbidden)
}

// The registry's version policy decides which versions it accepts.
func TestDeploy_VersionPolicy(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		release := e.newHosted("releases", map[string]any{"version_policy": "release"})
		snapshots := e.newHosted("snapshots", map[string]any{"version_policy": "snapshot"})
		releaseURL, snapshotURL := "/maven/"+release.Slug+"/", "/maven/"+snapshots.Slug+"/"

		rec := put(router, releaseURL+filePath("1.0-SNAPSHOT", "billing-1.0-SNAPSHOT.jar"), tokenA, []byte("x"))
		requireStatus(t, rec, http.StatusBadRequest)
		if !strings.Contains(rec.Body.String(), "release versions only") {
			t.Errorf("body = %q", rec.Body.String())
		}
		requireStatus(t, put(router, releaseURL+filePath("1.0.0", "billing-1.0.0.jar"), tokenA, []byte("x")), http.StatusCreated)

		rec = put(router, snapshotURL+filePath("1.0.0", "billing-1.0.0.jar"), tokenA, []byte("x"))
		requireStatus(t, rec, http.StatusBadRequest)
		if !strings.Contains(rec.Body.String(), "snapshot versions only") {
			t.Errorf("body = %q", rec.Body.String())
		}
		requireStatus(t, put(router, snapshotURL+filePath("1.0-SNAPSHOT", "billing-1.0-SNAPSHOT.jar"), tokenA, []byte("x")), http.StatusCreated)
		// The default registry takes both.
		requireStatus(t, put(router, hostedURL+"/"+filePath("2.0-SNAPSHOT", "billing-2.0-SNAPSHOT.jar"), tokenA, []byte("x")), http.StatusCreated)
		requireStatus(t, put(router, hostedURL+"/"+filePath("2.0", "billing-2.0.jar"), tokenA, []byte("x")), http.StatusCreated)
	})
}

// A publisher that never uploads maven-metadata.xml leaves the version staged
// until an administrator promotes it.
func TestPromote_AdminOnly(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPut(t, router, filePath("1.0.0", "billing-1.0.0.pom"), []byte("<project/>"))
		mustPut(t, router, filePath("1.0.0", "billing-1.0.0.jar"), []byte("jar"))
		jar := hostedURL + "/" + filePath("1.0.0", "billing-1.0.0.jar")
		requireStatus(t, get(router, jar), http.StatusNotFound)

		promote := adminPackages(e) + "/com.acme/billing/1.0.0:promote"
		for _, token := range []string{tokenA, tokenReader} {
			requireStatus(t, adminRequest(router, http.MethodPost, promote, token), http.StatusForbidden)
		}
		requireStatus(t, adminRequest(router, http.MethodPost, promote, tokenOther), http.StatusForbidden)
		requireStatus(t, get(router, jar), http.StatusNotFound)

		requireStatus(t, adminRequest(router, http.MethodPost, strings.Replace(promote, e.hosted, e.mirror, 1), tokenAdmin), http.StatusConflict)
		requireStatus(t, adminRequest(router, http.MethodPost, adminPackages(e)+"/com.acme/billing/9.9.9:promote", tokenAdmin), http.StatusNotFound)
		requireStatus(t, adminRequest(router, http.MethodPost, adminPackages(e)+"/com.acme/billing/1.0.0:demote", tokenAdmin), http.StatusNotFound)
		requireStatus(t, adminRequest(router, http.MethodPost, adminPackages(e)+"/com.acme/billing/1.0.0", tokenAdmin), http.StatusNotFound)

		rec := adminRequest(router, http.MethodPost, promote, tokenAdmin)
		requireStatus(t, rec, http.StatusOK)
		if !strings.Contains(rec.Body.String(), `"state":"ready"`) {
			t.Errorf("body = %s", rec.Body.String())
		}
		requireStatus(t, get(router, jar), http.StatusOK)
		if doc := readMetadata(t, router, gaDir+"maven-metadata.xml"); len(doc.Versioning.Versions) != 1 {
			t.Fatalf("versions = %v", doc.Versioning.Versions)
		}
		// Promoting again is a no-op.
		requireStatus(t, adminRequest(router, http.MethodPost, promote, tokenAdmin), http.StatusOK)
	})
}

// Group-level metadata carries a Maven plugin's prefix; it is stored from the
// client's upload and merged with the artifact document where a path is both.
func TestMetadata_GroupLevelPluginPrefixes(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		group := `<?xml version="1.0"?><metadata><plugins><plugin><name>Foo Maven Plugin</name><prefix>foo</prefix><artifactId>foo-maven-plugin</artifactId></plugin></plugins></metadata>`
		requireStatus(t, get(router, hostedURL+"/org/acme/plugins/maven-metadata.xml"), http.StatusNotFound)
		mustPut(t, router, "org/acme/plugins/maven-metadata.xml", []byte(group))
		doc := readMetadata(t, router, "org/acme/plugins/maven-metadata.xml")
		if len(doc.Plugins) != 1 || doc.Plugins[0].Prefix != "foo" || doc.Plugins[0].ArtifactID != "foo-maven-plugin" || doc.Plugins[0].Name != "Foo Maven Plugin" {
			t.Fatalf("plugins = %+v", doc.Plugins)
		}
		// Plugin entries are merged by prefix.
		more := `<metadata><plugins><plugin><prefix>bar</prefix><artifactId>bar-maven-plugin</artifactId></plugin></plugins></metadata>`
		mustPut(t, router, "org/acme/plugins/maven-metadata.xml", []byte(more))
		if doc := readMetadata(t, router, "org/acme/plugins/maven-metadata.xml"); len(doc.Plugins) != 2 {
			t.Fatalf("plugins = %+v", doc.Plugins)
		}
		requireStatus(t, get(router, "/maven/"+secondSlug+"/org/acme/plugins/maven-metadata.xml"), http.StatusNotFound)

		// The same path as an artifact: one document with both.
		mustPut(t, router, "org/acme/plugins/foo-maven-plugin/1.0/foo-maven-plugin-1.0.jar", []byte("jar"))
		art := `<metadata><groupId>org.acme.plugins</groupId><artifactId>foo-maven-plugin</artifactId><versioning><versions><version>1.0</version></versions></versioning></metadata>`
		mustPut(t, router, "org/acme/plugins/foo-maven-plugin/maven-metadata.xml", []byte(art))
		artDoc := readMetadata(t, router, "org/acme/plugins/foo-maven-plugin/maven-metadata.xml")
		if len(artDoc.Versioning.Versions) != 1 || len(artDoc.Plugins) != 0 {
			t.Fatalf("artifact metadata = %+v", artDoc)
		}
		mustPut(t, router, "org/acme/maven-metadata.xml", []byte(`<metadata><plugins><plugin><prefix>baz</prefix><artifactId>plugins</artifactId></plugin></plugins></metadata>`))
		mustPut(t, router, "org/acme/plugins/1.0/plugins-1.0.jar", []byte("jar"))
		mustPut(t, router, "org/acme/plugins/maven-metadata.xml", []byte(`<metadata><groupId>org.acme</groupId><artifactId>plugins</artifactId><versioning><versions><version>1.0</version></versions></versioning></metadata>`))
		merged := readMetadata(t, router, "org/acme/plugins/maven-metadata.xml")
		if merged.ArtifactID != "plugins" || len(merged.Versioning.Versions) != 1 || len(merged.Plugins) != 2 {
			t.Fatalf("a path that is both a group and an artifact serves %+v", merged)
		}
		for _, bad := range []string{
			`<metadata><plugins><plugin><artifactId>x</artifactId></plugin></plugins></metadata>`,
			`<metadata><plugins><plugin><prefix>a/b</prefix><artifactId>x</artifactId></plugin></plugins></metadata>`,
		} {
			requireStatus(t, put(router, hostedURL+"/org/acme/plugins/maven-metadata.xml", tokenA, []byte(bad)), http.StatusBadRequest)
		}
	})
}
