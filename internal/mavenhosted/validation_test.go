package mavenhosted_test

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Paths that are not valid Maven 2 layout paths are refused before anything is
// stored, and nothing is served at them.
func TestPut_PathValidation(t *testing.T) {
	cases := []struct {
		name string
		path string
		want int
	}{
		{"file not named for the artifact", filePath("1.0.0", "other-1.0.0.jar"), http.StatusBadRequest},
		{"file not named for the version", filePath("1.0.0", "billing-2.0.0.jar"), http.StatusBadRequest},
		{"file with no extension", filePath("1.0.0", "billing-1.0.0"), http.StatusBadRequest},
		{"file glued to the version", filePath("1.0.0", "billing-1.0.0x.jar"), http.StatusBadRequest},
		{"a directory", gaDir + "1.0.0/", http.StatusBadRequest},
		{"too shallow", "billing/1.0.0.jar", http.StatusBadRequest},
		{"prefixes file", ".meta/prefixes.txt", http.StatusBadRequest},
		{"archetype catalog", "archetype-catalog.xml", http.StatusBadRequest},
		{"dot segment", "com/acme/../billing/1.0.0/billing-1.0.0.jar", http.StatusBadRequest},
		{"empty segment", "com//acme/billing/1.0.0/billing-1.0.0.jar", http.StatusBadRequest},
		{"dot in a group segment", "com/ac.me/billing/1.0.0/billing-1.0.0.jar", http.StatusBadRequest},
		{"encoded traversal", "com/acme/billing/1.0.0/billing%2f..%2f1.0.0.jar", http.StatusBadRequest},
		{"query character", "com/acme/billing/1.0.0/billing-1.0.0.jar%3Fx=1", http.StatusBadRequest},
		{"fragment character", "com/acme/billing/1.0.0/billing-1.0.0.jar%23x", http.StatusBadRequest},
		{"control character", "com/acme/billing/1.0.0/billing-1.0.0%00.jar", http.StatusBadRequest},
		{"space", "com/acme/billing/1.0.0/billing-1.0.0%20.jar", http.StatusBadRequest},
		{"lowercase snapshot", "com/acme/billing/1.0-snapshot/billing-1.0-snapshot.jar", http.StatusBadRequest},
		{"timestamped release directory", "com/acme/billing/1.0-20260101.100000-1/billing-1.0-20260101.100000-1.jar", http.StatusBadRequest},
		{"snapshot build number zero", "com/acme/billing/1.0-SNAPSHOT/billing-1.0-20260101.100000-0.jar", http.StatusBadRequest},
		{"snapshot file of another version", "com/acme/billing/1.0-SNAPSHOT/billing-2.0-20260101.100000-1.jar", http.StatusBadRequest},
		{"fine", filePath("1.0.0", "billing-1.0.0.jar"), http.StatusCreated},
		{"a classifier", filePath("1.0.0", "billing-1.0.0-tests.jar"), http.StatusCreated},
		{"a dotted artifactId", "io/x/jakarta.servlet-api/6.0.0/jakarta.servlet-api-6.0.0.jar", http.StatusCreated},
	}
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				rec := put(router, hostedURL+"/"+tc.path, tokenA, []byte("x"))
				if rec.Code != tc.want {
					t.Fatalf("PUT %s: status = %d, want %d (body: %s)", tc.path, rec.Code, tc.want, rec.Body.String())
				}
			})
		}
	})
}

// A client's maven-metadata.xml must be XML that says what its path says.
func TestPut_MetadataValidation(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPut(t, router, filePath("1.0.0", "billing-1.0.0.jar"), []byte("jar"))
		path := hostedURL + "/" + gaDir + "maven-metadata.xml"

		for name, body := range map[string]string{
			"not xml":          "not xml at all",
			"empty":            "",
			"truncated":        `<metadata><groupId>com.acme`,
			"another artifact": `<metadata><groupId>com.acme</groupId><artifactId>other</artifactId><versioning><versions><version>1.0.0</version></versions></versioning></metadata>`,
			"another group":    `<metadata><groupId>org.evil</groupId><artifactId>billing</artifactId><versioning><versions><version>1.0.0</version></versions></versioning></metadata>`,
			"wrong root":       `<project><versioning><versions><version>1.0.0</version></versions></versioning></project>`,
			"mismatched tags":  `<metadata><groupId>com.acme</artifactId></metadata>`,
		} {
			rec := put(router, path, tokenA, []byte(body))
			if rec.Code != http.StatusBadRequest {
				t.Errorf("%s: status = %d, want 400 (body: %s)", name, rec.Code, rec.Body.String())
			}
		}
		requireStatus(t, get(router, path), http.StatusNotFound)

		// Entities are not expanded and unknown elements are ignored.
		bomb := `<?xml version="1.0"?><!DOCTYPE m [<!ENTITY a "aaaaaaaaaaaaaaaaaaaa"><!ENTITY b "&a;&a;&a;&a;&a;&a;&a;&a;&a;&a;">]><metadata><groupId>&b;</groupId></metadata>`
		if rec := put(router, path, tokenA, []byte(bomb)); rec.Code != http.StatusBadRequest && rec.Code != http.StatusCreated {
			t.Errorf("entity bomb: status = %d", rec.Code)
		}
		requireStatus(t, put(router, path, tokenA, []byte(`<metadata><groupId>com.acme</groupId><artifactId>billing</artifactId><extra><deep>1</deep></extra><versioning><versions><version>1.0.0</version><version>bad/version</version><version>2.0.0</version></versions></versioning></metadata>`)), http.StatusCreated)
		doc := readMetadata(t, router, gaDir+"maven-metadata.xml")
		if len(doc.Versioning.Versions) != 1 || doc.Versioning.Versions[0] != "1.0.0" {
			t.Fatalf("versions = %v: a version without files, or invalid, is not invented", doc.Versioning.Versions)
		}
	})
}

// countingReader records how many body bytes the handler actually pulled.
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func countedPut(router http.Handler, path string, body []byte, contentLength int64) (*httptest.ResponseRecorder, *countingReader) {
	cr := &countingReader{r: bytes.NewReader(body)}
	req := httptest.NewRequest(http.MethodPut, path, cr)
	req.ContentLength = contentLength
	req.SetBasicAuth("ci", tokenA)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec, cr
}

func requireNoFile(t *testing.T, e *env, version, name string) {
	t.Helper()
	if _, _, err := e.packages.GetFile(t.Context(), e.tenant, e.hosted, groupID, artifact, version, filePath(version, name)); err == nil {
		t.Fatal("an oversize file was deployed")
	}
}

// A deploy is bounded: an oversize Content-Length is refused before the body is
// read, a chunked body stops at the limit, a file just over is refused and a
// file at the limit is accepted.
func TestPut_BodyBounds(t *testing.T) {
	const limit = 1024
	jar := hostedURL + "/" + filePath("1.0.0", "billing-1.0.0.jar")
	eachStore(t, func(t *testing.T, e *env) {
		e.handler.MaxDeployBytes = limit
		router := e.router()

		big := make([]byte, 32<<20)
		rec, cr := countedPut(router, jar, big, int64(len(big)))
		requireStatus(t, rec, http.StatusRequestEntityTooLarge)
		if cr.n != 0 {
			t.Fatalf("the handler read %d body bytes despite an oversize Content-Length", cr.n)
		}
		rec, cr = countedPut(router, jar, big, -1)
		requireStatus(t, rec, http.StatusRequestEntityTooLarge)
		if cr.n > 1<<20 {
			t.Fatalf("the handler read %d body bytes of a chunked body, want well under 1 MiB", cr.n)
		}
		rec, _ = countedPut(router, jar, make([]byte, limit+1), -1)
		requireStatus(t, rec, http.StatusRequestEntityTooLarge)
		requireNoFile(t, e, "1.0.0", "billing-1.0.0.jar")

		rec, _ = countedPut(router, jar, bytes.Repeat([]byte("j"), limit), limit)
		requireStatus(t, rec, http.StatusCreated)
		_, f, err := e.packages.GetFile(t.Context(), e.tenant, e.hosted, groupID, artifact, "1.0.0", filePath("1.0.0", "billing-1.0.0.jar"))
		if err != nil || f.SizeBytes != limit {
			t.Fatalf("stored file = %+v, %v; want %d bytes", f, err, limit)
		}
	})
}

// The small files have their own caps: a signature and a Sigstore bundle 1 MiB,
// a checksum 64 KiB and the metadata 1 MiB, whatever the file limit is.
func TestPut_SmallFileCaps(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		base := hostedURL + "/"
		for _, path := range []string{
			filePath("1.0.0", "billing-1.0.0.jar.asc"),
			filePath("1.0.0", "billing-1.0.0.jar.sigstore.json"),
		} {
			rec, cr := countedPut(router, base+path, make([]byte, 32<<20), -1)
			requireStatus(t, rec, http.StatusRequestEntityTooLarge)
			if cr.n > 2<<20 {
				t.Errorf("%s: the handler read %d bytes, want at most the cap", path, cr.n)
			}
		}
		rec, cr := countedPut(router, base+filePath("1.0.0", "billing-1.0.0.jar.sha1"), make([]byte, 32<<20), -1)
		requireStatus(t, rec, http.StatusRequestEntityTooLarge)
		if cr.n > 1<<20 {
			t.Errorf("checksum: the handler read %d bytes", cr.n)
		}
		rec, cr = countedPut(router, base+gaDir+"maven-metadata.xml", []byte(strings.Repeat("<a/>", 1<<20)), -1)
		requireStatus(t, rec, http.StatusRequestEntityTooLarge)
		if cr.n > 2<<20 {
			t.Errorf("metadata: the handler read %d bytes", cr.n)
		}
		rec, _ = countedPut(router, base+gaDir+"maven-metadata.xml.sha1", make([]byte, 1<<20), -1)
		requireStatus(t, rec, http.StatusRequestEntityTooLarge)
	})
}
