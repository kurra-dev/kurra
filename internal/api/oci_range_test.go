package api

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

const rangeBlobBody = "0123456789"

// noRangeStore is a store that reports sizes but cannot read from an offset: embedding the interface hides the
// memstore's GetRange.
type noRangeStore struct {
	storage.Store
	stat storage.Stater
}

func (s noRangeStore) Stat(ctx context.Context, key string) (storage.ObjectInfo, error) {
	return s.stat.Stat(ctx, key)
}

// ociRangeEnv serves a cached docker blob that streams (the registry has no delivery mode).
func ociRangeEnv(t *testing.T, store storage.Store) (http.Handler, Deps) {
	t.Helper()
	deps, upstreams := pushOCITestDeps(t)
	deps.Gateway.Buckets = storagetest.Shared{Store: store}
	upstreams.byHostname["mirror.test"] = ociTestUpstream{TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}
	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "blobs/" + ociGateBlobDigest}
	if _, err := deps.Gateway.PutDirect(context.Background(), auth.Principal{TenantID: "t1"}, art, bytes.NewBufferString(rangeBlobBody)); err != nil {
		t.Fatalf("PutDirect: %v", err)
	}
	return ociTestHostRouter(deps, upstreams), deps
}

func ociBlobWithRange(router http.Handler, digest, rangeHeader string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/blobs/"+digest, nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer kurra_test")
	if rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestOCI_BlobGet_RangeOnACachedBlob(t *testing.T) {
	cases := []struct {
		rng          string
		status       int
		contentRange string
		body         string
	}{
		{"bytes=4-", http.StatusPartialContent, "bytes 4-9/10", "456789"},
		{"bytes=2-5", http.StatusPartialContent, "bytes 2-5/10", "2345"},
		{"bytes=-3", http.StatusPartialContent, "bytes 7-9/10", "789"},
		{"bytes=0-", http.StatusPartialContent, "bytes 0-9/10", rangeBlobBody},
		{"bytes=8-99", http.StatusPartialContent, "bytes 8-9/10", "89"},
		{"bytes=10-", http.StatusRequestedRangeNotSatisfiable, "bytes */10", ""},
		// Headers it ignores get the whole blob, as without a Range header.
		{"bytes=0-1,4-5", http.StatusOK, "", rangeBlobBody},
		{"items=1-2", http.StatusOK, "", rangeBlobBody},
		{"bytes=abc", http.StatusOK, "", rangeBlobBody},
		{"", http.StatusOK, "", rangeBlobBody},
	}
	for _, tc := range cases {
		t.Run(tc.rng, func(t *testing.T) {
			router, _ := ociRangeEnv(t, storagetest.NewPresignStore())

			rec := ociBlobWithRange(router, ociGateBlobDigest, tc.rng)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tc.status, rec.Body.String())
			}
			if got := rec.Header().Get("Content-Range"); got != tc.contentRange {
				t.Fatalf("Content-Range = %q, want %q", got, tc.contentRange)
			}
			if tc.status == http.StatusRequestedRangeNotSatisfiable {
				return
			}
			if rec.Body.String() != tc.body {
				t.Fatalf("body = %q, want %q", rec.Body.String(), tc.body)
			}
			// A whole blob states its length too, so a client can tell a cut from a finish.
			if got, want := rec.Header().Get("Content-Length"), fmt.Sprint(len(tc.body)); got != want {
				t.Fatalf("Content-Length = %q, want %q", got, want)
			}
			if got := rec.Header().Get("Accept-Ranges"); got != "bytes" {
				t.Fatalf("Accept-Ranges = %q, want bytes", got)
			}
		})
	}
}

// A store that cannot read from an offset serves the whole blob as a 200, which the client starts over from.
func TestOCI_BlobGet_RangeOnAStoreThatCannotReadFromAnOffsetIsServedWhole(t *testing.T) {
	mem := storagetest.NewPresignStore()
	router, _ := ociRangeEnv(t, noRangeStore{Store: mem, stat: mem})

	rec := ociBlobWithRange(router, ociGateBlobDigest, "bytes=4-")
	if rec.Code != http.StatusOK || rec.Body.String() != rangeBlobBody {
		t.Fatalf("status = %d, body %q; want the whole blob as a 200", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Range"); got != "" {
		t.Fatalf("Content-Range = %q on a whole-blob 200", got)
	}
}

// A blob that is not cached yet is fetched and served whole whatever the Range asks; once it is cached the same
// request resumes it, without another trip upstream.
func TestOCI_BlobGet_RangeOnAMissIsServedWholeThenResumes(t *testing.T) {
	deps, upstreams := pushOCITestDeps(t)
	deps.Gateway.Buckets = storagetest.Shared{Store: storagetest.NewPresignStore()}
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: rangeBlobBody}
	stubOCIAdapterFactory(t, adapter)
	upstreams.byHostname["mirror.test"] = ociTestUpstream{TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}
	router := ociTestHostRouter(deps, upstreams)
	digest := "sha256:" + sha256Hex(rangeBlobBody)

	rec := ociBlobWithRange(router, digest, "bytes=4-")
	if rec.Code != http.StatusOK || rec.Body.String() != rangeBlobBody {
		t.Fatalf("miss: status = %d, body %q; want the whole blob as a 200", rec.Code, rec.Body.String())
	}

	rec = ociBlobWithRange(router, digest, "bytes=4-")
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "456789" || rec.Header().Get("Content-Range") != "bytes 4-9/10" {
		t.Fatalf("hit: status = %d, Content-Range %q, body %q; want 206 bytes 4-9/10 456789",
			rec.Code, rec.Header().Get("Content-Range"), rec.Body.String())
	}
	if adapter.calls != 1 {
		t.Fatalf("upstream fetched %d times, want 1", adapter.calls)
	}
}

// A ranged read is held to the controls a whole read is: a blocked blob is refused, and so is a range past its end,
// which would otherwise say 416 about an artifact the GET refuses.
func TestOCI_BlobGet_RangeIsHeldToGovernance(t *testing.T) {
	block := policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged"}}
	cases := []struct {
		name   string
		setup  func(deps Deps)
		status int
	}{
		{"reputation block", func(deps Deps) { deps.Gateway.Reputation = fakeReputationChecker{verdict: block} }, http.StatusForbidden},
		{"blocklist block", func(deps Deps) { deps.Gateway.Blocklist = &fakeBlocklistChecker{verdict: block} }, http.StatusUnavailableForLegalReasons},
	}
	for _, tc := range cases {
		for _, rng := range []string{"bytes=4-", "bytes=10-"} {
			t.Run(tc.name+" "+rng, func(t *testing.T) {
				router, deps := ociRangeEnv(t, storagetest.NewPresignStore())
				tc.setup(deps)

				rec := ociBlobWithRange(router, ociGateBlobDigest, rng)
				if rec.Code != tc.status {
					t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tc.status, rec.Body.String())
				}
				if rec.Header().Get("Content-Range") != "" || rec.Body.String() == "456789" {
					t.Fatalf("a blocked blob answered the range: Content-Range %q, body %q", rec.Header().Get("Content-Range"), rec.Body.String())
				}
			})
		}
	}
}

// A redirect hands the Range header to storage with the client, so kurra does not range it.
func TestOCI_BlobGet_RangeOnARedirectIsLeftToStorage(t *testing.T) {
	router, _, store := ociCachedBlobEnv(t)

	rec := ociBlobWithRange(router, ociGateBlobDigest, "bytes=4-")
	if rec.Code != http.StatusTemporaryRedirect {
		t.Fatalf("status = %d, want 307", rec.Code)
	}
	if n := len(store.Presigns()); n != 1 {
		t.Fatalf("presign calls = %d, want 1", n)
	}
}

func TestOCI_BlobHead_AdvertisesRanges(t *testing.T) {
	router, _ := ociRangeEnv(t, storagetest.NewPresignStore())

	rec := ociBlobRequest(router, http.MethodHead)
	if rec.Code != http.StatusOK || rec.Header().Get("Accept-Ranges") != "bytes" {
		t.Fatalf("status = %d, Accept-Ranges = %q; want 200 and bytes", rec.Code, rec.Header().Get("Accept-Ranges"))
	}
}
