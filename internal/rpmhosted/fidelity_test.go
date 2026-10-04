package rpmhosted_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

// getWith sends a GET or HEAD as dnf does, with extra request headers.
func (e *env) getWith(method, path string, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.SetBasicAuth("token", tokenMember)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	return serve(e.router, req)
}

// Every hosted file carries validators; HEAD answers the GET's headers without
// a body, If-None-Match is a 304 and Range is a 206 with the slice.
func TestHosted_ValidatorsHeadAndRange(t *testing.T) {
	e := newEnv(t)
	s := newSigner(t)
	e.registerKeys(t, e.signed, s.public(t))
	pkg := testRPM(t)
	e.mustUpload(t, e.signed, pkg)
	_, repomd := e.pending(t, e.signed)
	requireStatus(t, e.putSignature(e.signed, "", s.sign(t, repomd)), http.StatusOK)

	primary := "/rpm/signed/repodata/" + metadataName(t, string(repomd), "primary")
	for _, path := range []string{
		"/rpm/signed/repodata/repomd.xml",
		"/rpm/signed/repodata/repomd.xml.asc",
		"/rpm/signed/repodata/repomd.xml.key",
		primary,
		"/rpm/signed/Packages/kurra-test-1.0.0-1.noarch.rpm",
	} {
		t.Run(path, func(t *testing.T) {
			get := e.getMember(path)
			requireStatus(t, get, http.StatusOK)
			etag := get.Header().Get("ETag")
			if etag == "" {
				t.Fatal("no ETag")
			}
			body := get.Body.Bytes()

			head := e.getWith(http.MethodHead, path)
			requireStatus(t, head, http.StatusOK)
			if head.Body.Len() != 0 || head.Header().Get("ETag") != etag {
				t.Errorf("HEAD: body %d bytes, ETag %q (GET %q)", head.Body.Len(), head.Header().Get("ETag"), etag)
			}
			if head.Header().Get("Content-Length") != strconv.Itoa(len(body)) {
				t.Errorf("HEAD Content-Length = %q, want %d", head.Header().Get("Content-Length"), len(body))
			}

			nm := e.getWith(http.MethodGet, path, "If-None-Match", etag)
			if nm.Code != http.StatusNotModified || nm.Body.Len() != 0 {
				t.Errorf("If-None-Match: status %d, body %d bytes", nm.Code, nm.Body.Len())
			}
			if other := e.getWith(http.MethodGet, path, "If-None-Match", `"other"`); other.Code != http.StatusOK {
				t.Errorf("a different ETag: status %d, want 200", other.Code)
			}

			part := e.getWith(http.MethodGet, path, "Range", "bytes=2-9")
			if part.Code != http.StatusPartialContent || !bytes.Equal(part.Body.Bytes(), body[2:10]) {
				t.Errorf("Range: status %d, body %q", part.Code, part.Body.String())
			}
			if part.Header().Get("Content-Range") != "bytes 2-9/"+strconv.Itoa(len(body)) {
				t.Errorf("Content-Range = %q", part.Header().Get("Content-Range"))
			}
			tail := e.getWith(http.MethodGet, path, "Range", "bytes=-5")
			if tail.Code != http.StatusPartialContent || !bytes.Equal(tail.Body.Bytes(), body[len(body)-5:]) {
				t.Errorf("suffix Range: status %d, body %q", tail.Code, tail.Body.String())
			}
			if past := e.getWith(http.MethodGet, path, "Range", "bytes="+strconv.Itoa(len(body)+10)+"-"); past.Code != http.StatusRequestedRangeNotSatisfiable {
				t.Errorf("Range past the end: status %d, want 416", past.Code)
			}
			// A stale If-Range validator means the whole file.
			if full := e.getWith(http.MethodGet, path, "Range", "bytes=0-3", "If-Range", `"stale"`); full.Code != http.StatusOK || !bytes.Equal(full.Body.Bytes(), body) {
				t.Errorf("If-Range with a stale validator: status %d", full.Code)
			}
		})
	}

	// The package's ETag is its content digest, so a changed repository does
	// not change it.
	if got, want := e.getMember("/rpm/signed/Packages/kurra-test-1.0.0-1.noarch.rpm").Header().Get("ETag"), `"`+sha256Hex(pkg)+`"`; got != want {
		t.Errorf("package ETag = %s, want %s", got, want)
	}
	// repomd.xml has Last-Modified, and If-Modified-Since with it is a 304.
	repo := e.getMember("/rpm/signed/repodata/repomd.xml")
	lm := repo.Header().Get("Last-Modified")
	if lm == "" {
		t.Fatal("repomd.xml has no Last-Modified")
	}
	if rec := e.getWith(http.MethodGet, "/rpm/signed/repodata/repomd.xml", "If-Modified-Since", lm); rec.Code != http.StatusNotModified {
		t.Errorf("If-Modified-Since: status %d, want 304", rec.Code)
	}
}

// A new upload changes repomd.xml's ETag; an unchanged repository keeps it.
func TestHosted_RepomdETagFollowsTheRepository(t *testing.T) {
	e := newEnv(t)
	e.mustUpload(t, e.hosted, testRPM(t))
	first := e.getMember("/rpm/corp/repodata/repomd.xml").Header().Get("ETag")
	if again := e.getMember("/rpm/corp/repodata/repomd.xml").Header().Get("ETag"); again != first {
		t.Fatalf("ETag changed without an upload: %s then %s", first, again)
	}
	e.mustUpload(t, e.hosted, headerFixture(t, "unsigned-v4.vfy-sup-1.0-1.noarch.rpm"))
	if next := e.getMember("/rpm/corp/repodata/repomd.xml").Header().Get("ETag"); next == first {
		t.Fatalf("ETag %s did not change after an upload", next)
	}
}

// kurra serves no metalink or mirrorlist: a repository that names one gets a
// 404 and a baseurl is the way to configure it.
func TestHosted_NoMetalinkOrMirrorlist(t *testing.T) {
	e := newEnv(t)
	e.mustUpload(t, e.hosted, testRPM(t))
	for _, path := range []string{"/rpm/corp/metalink", "/rpm/corp/mirrorlist", "/rpm/corp/repodata/repomd.xml.metalink", "/rpm/corp/repodata/repomd.xml.zck"} {
		requireStatus(t, e.getMember(path), http.StatusNotFound)
	}
}
