package pypihosted_test

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
)

const fileBody = "0123456789abcdefghij"

func uploadFileBody(t *testing.T, e *env) (path, sha string) {
	t.Helper()
	mustUpload(t, e.router(), uploadSpec{content: []byte(fileBody)})
	sha, _, _ = digests([]byte(fileBody))
	return "/pypi/main/files/my-package/my-package-1.0.0.tar.gz", sha
}

// HEAD answers the file's headers without a body, from the file row.
func TestFile_HeadAndHeaders(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	path, sha := uploadFileBody(t, e)

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		rec := send(router, method, path, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d", method, rec.Code)
		}
		if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(len(fileBody)) {
			t.Fatalf("%s Content-Length = %q, want %d", method, got, len(fileBody))
		}
		if got := rec.Header().Get("ETag"); got != `"`+sha+`"` {
			t.Fatalf("%s ETag = %q, want the strong sha256 tag", method, got)
		}
		if rec.Header().Get("Accept-Ranges") != "bytes" || rec.Header().Get("Content-Type") != "application/octet-stream" {
			t.Fatalf("%s Accept-Ranges = %q, Content-Type = %q", method, rec.Header().Get("Accept-Ranges"), rec.Header().Get("Content-Type"))
		}
		if rec.Header().Get("Last-Modified") == "" {
			t.Fatalf("%s has no Last-Modified", method)
		}
		wantBody := fileBody
		if method == http.MethodHead {
			wantBody = ""
		}
		if rec.Body.String() != wantBody {
			t.Fatalf("%s body = %q, want %q", method, rec.Body.String(), wantBody)
		}
	}

	// Conditional requests are answered without a body.
	if rec := send(router, http.MethodGet, path, map[string]string{"If-None-Match": `"` + sha + `"`}); rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Fatalf("If-None-Match: status = %d, body = %q, want an empty 304", rec.Code, rec.Body.String())
	}
	if rec := send(router, http.MethodGet, path, map[string]string{"If-None-Match": `"other"`}); rec.Code != http.StatusOK {
		t.Fatalf("If-None-Match of another tag: status = %d, want 200", rec.Code)
	}
}

// HEAD of a file that is not served is a 404, like GET.
func TestFile_HeadMissingRemovedAndMirror(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	path, _ := uploadFileBody(t, e)

	if rec := send(router, http.MethodHead, "/pypi/main/files/my-package/nope.tar.gz", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("HEAD of an unknown file: status = %d, want 404", rec.Code)
	}
	if rec := send(router, http.MethodHead, "/pypi/main/files/my-package/my-package-1.0.0.tar.gz.metadata", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("HEAD of a missing .metadata: status = %d, want 404", rec.Code)
	}
	removeRelease(t, e, "my-package", "1.0.0")
	if rec := send(router, http.MethodHead, path, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("HEAD of a removed file: status = %d, want 404", rec.Code)
	}
	if rec := send(router, http.MethodHead, "/pypi/pypi/files/left-pad/left-pad-1.0.0.tar.gz", nil); rec.Code != http.StatusMethodNotAllowed || e.upstreamHits.Load() != 0 {
		t.Fatalf("HEAD on a mirror: status = %d, upstream hits = %d, want 405 and none", rec.Code, e.upstreamHits.Load())
	}
}

// A Range request is a 206 with Content-Range, If-Range decides between the
// range and the whole file, and an unsatisfiable range is a 416.
func TestFile_RangeAndIfRange(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	path, sha := uploadFileBody(t, e)
	etag := `"` + sha + `"`

	rec := send(router, http.MethodGet, path, map[string]string{"Range": "bytes=2-5"})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != fileBody[2:6] {
		t.Fatalf("range: status = %d, body = %q, want 206 and %q", rec.Code, rec.Body.String(), fileBody[2:6])
	}
	if got := rec.Header().Get("Content-Range"); got != "bytes 2-5/"+strconv.Itoa(len(fileBody)) {
		t.Fatalf("Content-Range = %q", got)
	}
	if rec.Header().Get("ETag") != etag || rec.Header().Get("Content-Length") != "4" {
		t.Fatalf("range ETag = %q, Content-Length = %q", rec.Header().Get("ETag"), rec.Header().Get("Content-Length"))
	}

	// A resume from an offset, the way pip does.
	rec = send(router, http.MethodGet, path, map[string]string{"Range": "bytes=15-", "If-Range": etag})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != fileBody[15:] {
		t.Fatalf("resume: status = %d, body = %q, want 206 and %q", rec.Code, rec.Body.String(), fileBody[15:])
	}
	if rec = send(router, http.MethodGet, path, map[string]string{"Range": "bytes=-3"}); rec.Body.String() != fileBody[len(fileBody)-3:] {
		t.Fatalf("suffix range body = %q", rec.Body.String())
	}

	// A stale validator gets the whole file.
	rec = send(router, http.MethodGet, path, map[string]string{"Range": "bytes=2-5", "If-Range": `"stale"`})
	if rec.Code != http.StatusOK || rec.Body.String() != fileBody {
		t.Fatalf("stale If-Range: status = %d, body = %q, want 200 and the whole file", rec.Code, rec.Body.String())
	}
	if rec = send(router, http.MethodGet, path, map[string]string{"Range": "bytes=100-200"}); rec.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("unsatisfiable range: status = %d, want 416", rec.Code)
	}
	// Ranges answer from a temporary copy: nothing is left behind in the
	// bucket and the object itself is unchanged.
	if rec = get(router, path, "cg_test"); rec.Body.String() != fileBody {
		t.Fatalf("whole file after ranges = %q", rec.Body.String())
	}
}

// A wheel's .metadata is served with the same validators, always advertised
// in the index and answering HEAD and Range.
func TestFile_MetadataHeadRangeAndAdvertised(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	wheel := buildWheel(t, "demo_pkg", "1.0", ">=3.8")
	mustUpload(t, router, uploadSpec{name: "demo-pkg", version: "1.0", filetype: "bdist_wheel", content: wheel})
	doc := getIndex(t, e, "/pypi/main/simple/demo-pkg/", "cg_test")
	if len(doc.Files) != 1 || doc.Files[0].CoreMetadata["sha256"] == "" {
		t.Fatalf("index = %+v, want the wheel to advertise core-metadata", doc.Files)
	}
	metaSHA := doc.Files[0].CoreMetadata["sha256"]
	path := "/pypi/main/files/demo-pkg/demo_pkg-1.0-py3-none-any.whl.metadata"

	whole := send(router, http.MethodGet, path, nil)
	if whole.Code != http.StatusOK || whole.Header().Get("ETag") != `"`+metaSHA+`"` || whole.Header().Get("Accept-Ranges") != "bytes" {
		t.Fatalf("GET: status = %d, ETag = %q, Accept-Ranges = %q", whole.Code, whole.Header().Get("ETag"), whole.Header().Get("Accept-Ranges"))
	}
	head := send(router, http.MethodHead, path, nil)
	if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") != strconv.Itoa(whole.Body.Len()) {
		t.Fatalf("HEAD: status = %d, body = %d bytes, Content-Length = %q, want %d", head.Code, head.Body.Len(), head.Header().Get("Content-Length"), whole.Body.Len())
	}
	rng := send(router, http.MethodGet, path, map[string]string{"Range": "bytes=0-9"})
	if rng.Code != http.StatusPartialContent || rng.Body.String() != whole.Body.String()[:10] {
		t.Fatalf("Range: status = %d, body = %q", rng.Code, rng.Body.String())
	}
	if rec := send(router, http.MethodGet, path, map[string]string{"If-None-Match": `"` + metaSHA + `"`}); rec.Code != http.StatusNotModified {
		t.Fatalf("If-None-Match: status = %d, want 304", rec.Code)
	}
	if !strings.Contains(whole.Body.String(), "Requires-Python: >=3.8") {
		t.Fatalf("metadata body = %q", whole.Body.String())
	}
}

// Downloads are metered through the governance seam, and a HEAD or 304 is not
// a download.
func TestFile_DownloadsMeteredThroughGovernance(t *testing.T) {
	e := newEnv(t)
	gov := &fakeGovernance{}
	e.handler.Governance = gov
	router := e.router()
	path, sha := uploadFileBody(t, e)
	before := len(gov.kinds())

	send(router, http.MethodHead, path, nil)
	send(router, http.MethodGet, path, map[string]string{"If-None-Match": `"` + sha + `"`})
	if len(gov.kinds()) != before {
		t.Fatalf("events = %v: HEAD and 304 must not be metered", gov.kinds()[before:])
	}
	send(router, http.MethodGet, path, nil)
	send(router, http.MethodGet, path, map[string]string{"Range": "bytes=0-4"})
	events := gov.kinds()[before:]
	if len(events) != 2 || events[0] != "read" || events[1] != "read" {
		t.Fatalf("events = %v, want two reads", events)
	}
	if ev := gov.last(); ev.Bytes != 5 || ev.Name != "my-package" || ev.Registry.ID != hostedID {
		t.Fatalf("last read = %+v, want 5 bytes of my-package in the hosted registry", ev)
	}
}
