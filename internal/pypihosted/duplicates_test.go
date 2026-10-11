package pypihosted_test

import (
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// Duplicate semantics: an identical re-upload is a successful no-op, a
// different file under an existing name is rejected and leaves the original
// untouched, an in-flight claim answers 503 with Retry-After, and a removed
// filename is never reused.
func TestUpload_DuplicateSemantics(t *testing.T) {
	original := []byte("original bytes")
	other := []byte("different bytes")

	tests := []struct {
		name   string
		setup  func(t *testing.T, e *env)
		spec   uploadSpec
		want   int
		body   string
		header [2]string // header and value expected
	}{
		{
			name: "identical file again is 200",
			spec: uploadSpec{content: original},
			want: http.StatusOK,
		},
		{
			name: "different bytes under an existing filename is 400",
			spec: uploadSpec{content: other},
			want: http.StatusBadRequest,
			body: "File already exists",
		},
		{
			name: "a pending claim of the same file is 503 with Retry-After",
			setup: func(t *testing.T, e *env) {
				e.packages.seedPending("t1", hostedID, "my-package", "my-package-2.0.0.tar.gz")
			},
			spec:   uploadSpec{version: "2.0.0", content: original},
			want:   http.StatusServiceUnavailable,
			header: [2]string{"Retry-After", "5"},
		},
		{
			name: "a removed filename is 400",
			setup: func(t *testing.T, e *env) {
				removeRelease(t, e, "my-package", "1.0.0")
			},
			spec: uploadSpec{content: original},
			want: http.StatusBadRequest,
			body: "removed",
		},
		{
			name: "another file of a removed release is 403",
			setup: func(t *testing.T, e *env) {
				removeRelease(t, e, "my-package", "1.0.0")
			},
			spec: uploadSpec{filetype: "bdist_wheel", content: buildWheel(t, "my_package", "1.0.0", ">=3")},
			want: http.StatusForbidden,
			body: "removed",
		},
		{
			name: "a second sdist for the release is 400",
			spec: uploadSpec{filename: "my-package-1.0.0.zip", content: other},
			want: http.StatusBadRequest,
			body: "one sdist",
		},
		{
			name: "a wheel next to the sdist is fine",
			spec: uploadSpec{filetype: "bdist_wheel", content: buildWheel(t, "my_package", "1.0.0", ">=3")},
			want: http.StatusOK,
		},
		{
			name: "another spelling of the version joins the same release, so a second sdist is 400",
			spec: uploadSpec{version: "1.0", filename: "my-package-1.0.tar.gz", content: other},
			want: http.StatusBadRequest,
			body: "one sdist",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			router := e.router()
			mustUpload(t, router, uploadSpec{content: original})
			if tc.setup != nil {
				tc.setup(t, e)
			}
			blobs := e.blobs.Len()

			rec := upload(t, router, tc.spec)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tc.want, rec.Body.String())
			}
			if tc.body != "" && !strings.Contains(rec.Body.String(), tc.body) {
				t.Fatalf("body = %q, want it to mention %q", rec.Body.String(), tc.body)
			}
			if h := tc.header; h[0] != "" && rec.Header().Get(h[0]) != h[1] {
				t.Fatalf("%s = %q, want %q", h[0], rec.Header().Get(h[0]), h[1])
			}

			if tc.want != http.StatusOK && e.blobs.Len() != blobs {
				t.Fatalf("a rejected upload changed storage: %d objects, was %d", e.blobs.Len(), blobs)
			}
			// Whatever the answer, the original file is still served intact
			// (unless its release was removed on purpose).
			if !strings.Contains(tc.name, "removed") {
				rec := get(router, "/pypi/main/files/my-package/my-package-1.0.0.tar.gz", "kurra_test")
				if rec.Code != http.StatusOK || rec.Body.String() != string(original) {
					t.Fatalf("original file: status = %d, body = %q, want it intact", rec.Code, rec.Body.String())
				}
			}
		})
	}
}

func removeRelease(t *testing.T, e *env, name, version string) {
	t.Helper()
	path := "/api/v1/tenants/t1/registries/" + hostedID + "/pypi-packages/" + name + "/" + version
	if rec := doAdminRequest(e.router(), http.MethodDelete, path, tokenAdmin); rec.Code != http.StatusNoContent {
		t.Fatalf("remove release: status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

// A file that is still being uploaded is neither listed nor served, and a
// second upload of it answers 503 meanwhile.
func TestUpload_PendingClaimHiddenFromReadsAndAnswers503(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	var second, index, file int
	var retryAfter string
	e.packages.afterClaim = func() {
		e.packages.afterClaim = nil
		rec := upload(t, router, uploadSpec{})
		second, retryAfter = rec.Code, rec.Header().Get("Retry-After")
		index = get(router, "/pypi/main/simple/my-package/", "kurra_test").Code
		file = get(router, "/pypi/main/files/my-package/my-package-1.0.0.tar.gz", "kurra_test").Code
	}
	mustUpload(t, router, uploadSpec{})

	if second != http.StatusServiceUnavailable || retryAfter == "" {
		t.Fatalf("second upload during the first: status = %d, Retry-After = %q, want 503 with Retry-After", second, retryAfter)
	}
	if file != http.StatusNotFound {
		t.Fatalf("file GET while pending: status = %d, want 404", file)
	}
	if index != http.StatusOK {
		t.Fatalf("index GET while pending: status = %d, want 200", index)
	}
	if rec := get(router, "/pypi/main/files/my-package/my-package-1.0.0.tar.gz", "kurra_test"); rec.Code != http.StatusOK {
		t.Fatalf("file GET after the upload finished: status = %d, want 200", rec.Code)
	}
}

// A release removed while a file of it is being uploaded does not get the
// file: the upload fails and the file is never served.
func TestUpload_ReleaseRemovedMidUploadDoesNotPublish(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	mustUpload(t, router, uploadSpec{content: []byte("first")})
	e.packages.afterClaim = func() {
		e.packages.afterClaim = nil
		removeRelease(t, e, "my-package", "1.0.0")
	}

	rec := upload(t, router, uploadSpec{filetype: "bdist_wheel", content: buildWheel(t, "my_package", "1.0.0", ">=3")})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("upload racing a removal: status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
	}
	for _, name := range []string{"my-package-1.0.0.tar.gz", "my_package-1.0.0-py3-none-any.whl"} {
		if rec := get(router, "/pypi/main/files/my-package/"+name, "kurra_test"); rec.Code != http.StatusNotFound {
			t.Fatalf("%s after the race: status = %d, want 404", name, rec.Code)
		}
	}
}

// Of several concurrent uploads of one filename with different bytes exactly
// one wins; the others are told the file exists (or to retry), and the
// served file is the winner's, never a mixture.
func TestUpload_ConcurrentSameFile_ExactlyOneWins(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	const n = 8

	codes := make([]int, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			codes[i] = upload(t, router, uploadSpec{content: []byte{byte('a' + i), byte('a' + i)}}).Code
		}()
	}
	close(start)
	wg.Wait()

	won := 0
	for i, code := range codes {
		switch code {
		case http.StatusOK:
			won++
		case http.StatusBadRequest, http.StatusServiceUnavailable:
		default:
			t.Fatalf("uploader %d: status = %d, want 200, 400 or 503", i, code)
		}
	}
	if won != 1 {
		t.Fatalf("winners = %d of %d, want exactly 1 (codes %v)", won, n, codes)
	}
	doc := getIndex(t, e, "/pypi/main/simple/my-package/", "kurra_test")
	if len(doc.Files) != 1 {
		t.Fatalf("index files = %+v, want 1", doc.Files)
	}
	rec := get(router, "/pypi/main/files/my-package/my-package-1.0.0.tar.gz", "kurra_test")
	if sha, _, _ := digests(rec.Body.Bytes()); rec.Code != http.StatusOK || sha != doc.Files[0].Hashes["sha256"] {
		t.Fatalf("served file %q has sha256 %s, index says %s", rec.Body.String(), sha, doc.Files[0].Hashes["sha256"])
	}
}

// Of several concurrent uploads of the same bytes none fails permanently:
// each is 200 (it won or found it done) or 503 (retry), and at least one is
// 200.
func TestUpload_ConcurrentIdenticalFile_NoneFails(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	const n = 8

	codes := make([]int, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			codes[i] = upload(t, router, uploadSpec{content: []byte("same bytes")}).Code
		}()
	}
	close(start)
	wg.Wait()

	ok := 0
	for i, code := range codes {
		switch code {
		case http.StatusOK:
			ok++
		case http.StatusServiceUnavailable:
		default:
			t.Fatalf("uploader %d: status = %d, want 200 or 503", i, code)
		}
	}
	if ok == 0 {
		t.Fatalf("no upload succeeded (codes %v)", codes)
	}
	if e.blobs.Len() != 1 {
		t.Fatalf("objects = %d, want 1", e.blobs.Len())
	}
}

// A failed write leaves no claim behind (the upload can be retried) and no
// project row.
func TestUpload_FailedBlobWriteReleasesTheClaim(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	e.deps.Gateway.Buckets = noBucketResolver{}

	if rec := upload(t, router, uploadSpec{}); rec.Code != http.StatusFailedDependency {
		t.Fatalf("upload without a bucket: status = %d, want 424", rec.Code)
	}
	if _, err := e.packages.GetPackage(t.Context(), "t1", hostedID, "my-package"); err == nil {
		t.Fatal("a failed upload left a project row")
	}

	e.deps.Gateway.Buckets = storagetest.Shared{Store: e.blobs}
	mustUpload(t, router, uploadSpec{})
}

// Temporary files of an upload are removed whatever the outcome.
func TestUpload_TempFilesAreCleanedUp(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	e := newEnv(t)
	e.handler.MaxUploadBytes = 64
	router := e.router()

	mustUpload(t, router, uploadSpec{})                                                         // success
	upload(t, router, uploadSpec{version: "2.0.0", edit: set("sha256_digest", "bad")})          // validation failure
	upload(t, router, uploadSpec{version: "3.0.0", content: []byte(strings.Repeat("x", 4096))}) // too large
	upload(t, router, uploadSpec{})                                                             // identical duplicate

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("%d temporary files left behind: %v", len(entries), entries)
	}
}
