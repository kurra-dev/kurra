package api

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

var rangeArtifact = registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

// genericRangeEnv serves a mirror artifact through serveArtifactWithAdapter, the route every ecosystem's file download
// shares, with the artifact cached when body is not empty.
func genericRangeEnv(t *testing.T, store storage.Store, body string, adapter registry.Adapter) (http.Handler, Deps) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	deps, _, _ := newOCITestDeps(t)
	deps.Gateway.Buckets = storagetest.Shared{Store: store}
	principal := auth.Principal{TenantID: "t1"}
	if body != "" {
		if _, err := deps.Gateway.PutDirect(context.Background(), principal, rangeArtifact, bytes.NewBufferString(body)); err != nil {
			t.Fatalf("PutDirect: %v", err)
		}
	}
	r := gin.New()
	r.GET("/artifact", func(c *gin.Context) {
		c.Set(principalContextKey, principal)
		serveArtifactWithAdapter(c, deps, rangeArtifact, adapter, registries.RouteArtifact)
	})
	return r, deps
}

func getWithHeaders(router http.Handler, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/artifact", nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestServeArtifact_RangeOnACachedArtifact(t *testing.T) {
	cases := []struct {
		name         string
		headers      map[string]string
		status       int
		contentRange string
		body         string
	}{
		{"open end", map[string]string{"Range": "bytes=4-"}, http.StatusPartialContent, "bytes 4-9/10", "456789"},
		{"bounded", map[string]string{"Range": "bytes=2-5"}, http.StatusPartialContent, "bytes 2-5/10", "2345"},
		{"suffix", map[string]string{"Range": "bytes=-3"}, http.StatusPartialContent, "bytes 7-9/10", "789"},
		{"from the start", map[string]string{"Range": "bytes=0-"}, http.StatusPartialContent, "bytes 0-9/10", rangeBlobBody},
		{"past the end", map[string]string{"Range": "bytes=10-"}, http.StatusRequestedRangeNotSatisfiable, "bytes */10", ""},
		{"zero suffix", map[string]string{"Range": "bytes=-0"}, http.StatusRequestedRangeNotSatisfiable, "bytes */10", ""},
		{"several ranges are ignored", map[string]string{"Range": "bytes=0-1,4-5"}, http.StatusOK, "", rangeBlobBody},
		{"malformed is ignored", map[string]string{"Range": "bytes=abc"}, http.StatusOK, "", rangeBlobBody},
		{"an entity-tag If-Range is answered whole", map[string]string{"Range": "bytes=4-", "If-Range": `"abc"`}, http.StatusOK, "", rangeBlobBody},
		{"no Range", nil, http.StatusOK, "", rangeBlobBody},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			router, _ := genericRangeEnv(t, storagetest.NewPresignStore(), rangeBlobBody, &fakeOCIAdapter{ecosystem: "npm", body: "upstream"})

			rec := getWithHeaders(router, tc.headers)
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
			// A whole file states its length too, so a client can tell a cut from a finish.
			if got, want := rec.Header().Get("Content-Length"), fmt.Sprint(len(tc.body)); got != want {
				t.Fatalf("Content-Length = %q, want %q", got, want)
			}
			if got := rec.Header().Get("Accept-Ranges"); got != "bytes" {
				t.Fatalf("Accept-Ranges = %q, want bytes", got)
			}
		})
	}
}

// A client resuming a download sends the Last-Modified it was given as If-Range (apt does). Kurra gives one on the first
// answer, a hit or a freshly filled miss, and resumes only when the client sends it back unchanged.
func TestServeArtifact_ResumesWhenIfRangeIsTheLastModified(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cached string
	}{{"hit", rangeBlobBody}, {"filled miss", ""}} {
		t.Run(tc.name, func(t *testing.T) {
			router, _ := genericRangeEnv(t, storagetest.NewPresignStore(), tc.cached, &fakeOCIAdapter{ecosystem: "npm", body: rangeBlobBody})

			first := getWithHeaders(router, nil)
			lm := first.Header().Get("Last-Modified")
			if first.Code != http.StatusOK || lm == "" {
				t.Fatalf("first answer: status = %d, Last-Modified = %q; want a 200 with a validator", first.Code, lm)
			}
			modified, err := http.ParseTime(lm)
			if err != nil {
				t.Fatalf("Last-Modified %q is not an HTTP date: %v", lm, err)
			}

			rec := getWithHeaders(router, map[string]string{"Range": "bytes=4-", "If-Range": lm})
			if rec.Code != http.StatusPartialContent || rec.Body.String() != "456789" {
				t.Fatalf("matching If-Range: status = %d, body %q; want 206 456789", rec.Code, rec.Body.String())
			}
			if got := rec.Header().Get("Last-Modified"); got != lm {
				t.Fatalf("206 Last-Modified = %q, want %q", got, lm)
			}

			for name, date := range map[string]string{
				"an older date":   modified.Add(-time.Hour).UTC().Format(http.TimeFormat),
				"a newer date":    modified.Add(time.Hour).UTC().Format(http.TimeFormat),
				"an entity-tag":   `"` + lm + `"`,
				"not a validator": "yesterday",
			} {
				rec := getWithHeaders(router, map[string]string{"Range": "bytes=4-", "If-Range": date})
				if rec.Code != http.StatusOK || rec.Body.String() != rangeBlobBody {
					t.Fatalf("If-Range %s: status = %d, body %q; want the whole artifact as a 200", name, rec.Code, rec.Body.String())
				}
			}
		})
	}
}

// bareBodyStore returns plain bodies, with none of the metadata a store can hand back with a read.
type bareBodyStore struct{ storage.Store }

func (s bareBodyStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	rc, err := s.Store.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	return struct{ io.ReadCloser }{rc}, nil
}

// A body that comes with no size is still served whole, with no length (it is streamed, as before) and no validator.
func TestServeArtifact_ABodyWithoutASizeIsServedWholeWithoutALength(t *testing.T) {
	router, _ := genericRangeEnv(t, bareBodyStore{storagetest.NewPresignStore()}, rangeBlobBody, &fakeOCIAdapter{ecosystem: "npm", body: "upstream"})

	rec := getWithHeaders(router, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != rangeBlobBody {
		t.Fatalf("status = %d, body %q; want the whole artifact", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Length"); got != "" {
		t.Fatalf("Content-Length = %q for a body of unknown size", got)
	}
	if got := rec.Header().Get("Last-Modified"); got != "" {
		t.Fatalf("Last-Modified = %q for a body of unknown time", got)
	}
}

// A store that cannot read from an offset serves the whole artifact as a 200, which the client starts over from.
func TestServeArtifact_RangeOnAStoreThatCannotReadFromAnOffsetIsServedWhole(t *testing.T) {
	mem := storagetest.NewPresignStore()
	router, _ := genericRangeEnv(t, noRangeStore{Store: mem, stat: mem}, rangeBlobBody, &fakeOCIAdapter{ecosystem: "npm", body: "upstream"})

	rec := getWithHeaders(router, map[string]string{"Range": "bytes=4-"})
	if rec.Code != http.StatusOK || rec.Body.String() != rangeBlobBody || rec.Header().Get("Content-Range") != "" {
		t.Fatalf("status = %d, Content-Range %q, body %q; want the whole artifact as a 200", rec.Code, rec.Header().Get("Content-Range"), rec.Body.String())
	}
}

// An artifact that is not cached is fetched and served whole whatever the Range asks; once cached the same request resumes
// it, without another trip upstream.
func TestServeArtifact_RangeOnAMissIsServedWholeThenResumes(t *testing.T) {
	adapter := &fakeOCIAdapter{ecosystem: "npm", body: rangeBlobBody}
	router, _ := genericRangeEnv(t, storagetest.NewPresignStore(), "", adapter)

	rec := getWithHeaders(router, map[string]string{"Range": "bytes=4-"})
	if rec.Code != http.StatusOK || rec.Body.String() != rangeBlobBody {
		t.Fatalf("miss: status = %d, body %q; want the whole artifact as a 200", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Accept-Ranges") != "" {
		t.Fatalf("a miss advertises Accept-Ranges: %q", rec.Header().Get("Accept-Ranges"))
	}
	if got := rec.Header().Get("Content-Length"); got != fmt.Sprint(len(rangeBlobBody)) {
		t.Fatalf("a filled miss: Content-Length = %q, want %d", got, len(rangeBlobBody))
	}

	rec = getWithHeaders(router, map[string]string{"Range": "bytes=4-"})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "456789" || rec.Header().Get("Content-Range") != "bytes 4-9/10" {
		t.Fatalf("hit: status = %d, Content-Range %q, body %q; want 206 bytes 4-9/10 456789",
			rec.Code, rec.Header().Get("Content-Range"), rec.Body.String())
	}
	if adapter.calls != 1 {
		t.Fatalf("upstream fetched %d times, want 1", adapter.calls)
	}
}

// A ranged read is held to the controls a whole read is, and so is a range past the end, which would otherwise say 416
// about an artifact the GET refuses.
func TestServeArtifact_RangeIsHeldToGovernance(t *testing.T) {
	block := policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged"}}
	for _, rng := range []string{"bytes=4-", "bytes=10-"} {
		t.Run(rng, func(t *testing.T) {
			router, deps := genericRangeEnv(t, storagetest.NewPresignStore(), rangeBlobBody, &fakeOCIAdapter{ecosystem: "npm", body: "upstream"})
			deps.Gateway.Blocklist = &fakeBlocklistChecker{verdict: block}

			rec := getWithHeaders(router, map[string]string{"Range": rng})
			if rec.Code != http.StatusUnavailableForLegalReasons {
				t.Fatalf("status = %d, want 451 (body: %s)", rec.Code, rec.Body.String())
			}
			if rec.Header().Get("Content-Range") != "" || rec.Body.String() == "456789" {
				t.Fatalf("a blocked artifact answered the range: Content-Range %q, body %q", rec.Header().Get("Content-Range"), rec.Body.String())
			}
		})
	}
}
