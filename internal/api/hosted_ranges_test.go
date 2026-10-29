package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// openRecorder records the offset of every read it opens.
type openRecorder struct {
	storage.Store
	mu      sync.Mutex
	offsets []int64
}

func (s *openRecorder) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	s.record(0)
	return s.Store.Get(ctx, key)
}

func (s *openRecorder) GetRange(ctx context.Context, key string, offset int64) (io.ReadCloser, error) {
	s.record(offset)
	return s.Store.(storage.RangeGetter).GetRange(ctx, key, offset)
}

func (s *openRecorder) record(offset int64) {
	s.mu.Lock()
	s.offsets = append(s.offsets, offset)
	s.mu.Unlock()
}

func recordOpens(r *hostedRig) *openRecorder {
	rec := &openRecorder{Store: r.store.Store}
	r.gw.Buckets = storagetest.Shared{Store: rec}
	return rec
}

// Storage is opened once, where the answer starts, whatever the request.
func TestServeHostedFile_OpensStorageOnceAtTheAnswersStart(t *testing.T) {
	manyRanges := "bytes=" + strings.Repeat("0-0,", 999) + "0-0"
	for _, tc := range []struct {
		name   string
		header http.Header
		status int
		body   string
		offset int64
	}{
		{"whole file", nil, http.StatusOK, "0123456789abcdef", 0},
		{"one range", http.Header{"Range": {"bytes=4-9"}}, http.StatusPartialContent, "456789", 4},
		{"a suffix range", http.Header{"Range": {"bytes=-3"}}, http.StatusPartialContent, "def", 13},
		{"two ranges get the whole file", http.Header{"Range": {"bytes=0-1,4-5"}}, http.StatusOK, "0123456789abcdef", 0},
		{"a thousand ranges get the whole file", http.Header{"Range": {manyRanges}}, http.StatusOK, "0123456789abcdef", 0},
		{"a matching If-Range ETag keeps the range", http.Header{"Range": {"bytes=4-9"}, "If-Range": {`"abc"`}}, http.StatusPartialContent, "456789", 4},
		{"a stale If-Range ETag gets the whole file", http.Header{"Range": {"bytes=4-9"}, "If-Range": {`"old"`}}, http.StatusOK, "0123456789abcdef", 0},
		{"several ranges with a matching If-Range get the whole file", http.Header{"Range": {"bytes=0-1,4-5"}, "If-Range": {`"abc"`}}, http.StatusOK, "0123456789abcdef", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newHostedRig(t)
			opens := recordOpens(r)
			rec := r.do(http.MethodGet, tc.header)
			if rec.Code != tc.status || rec.Body.String() != tc.body {
				t.Fatalf("status = %d, body %q, want %d with %q", rec.Code, rec.Body.String(), tc.status, tc.body)
			}
			if ct := rec.Header().Get("Content-Type"); strings.HasPrefix(ct, "multipart/") {
				t.Fatalf("Content-Type = %q, want no multipart answer", ct)
			}
			if !slices.Equal(opens.offsets, []int64{tc.offset}) {
				t.Fatalf("storage opened at %v, want once at %d", opens.offsets, tc.offset)
			}
		})
	}
}

// A conditional request answered without a body never opens storage.
func TestServeHostedFile_NoBodyNoStorageRead(t *testing.T) {
	for _, tc := range []struct {
		name   string
		header http.Header
		status int
	}{
		{"not modified", http.Header{"If-None-Match": {`"abc"`}}, http.StatusNotModified},
		{"precondition failed", http.Header{"If-Match": {`"other"`}}, http.StatusPreconditionFailed},
		{"unsatisfiable range", http.Header{"Range": {"bytes=99-"}}, http.StatusRequestedRangeNotSatisfiable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newHostedRig(t)
			opens := recordOpens(r)
			if rec := r.do(http.MethodGet, tc.header); rec.Code != tc.status {
				t.Fatalf("status = %d, want %d", rec.Code, tc.status)
			}
			if len(opens.offsets) != 0 {
				t.Fatalf("storage opened at %v, want never", opens.offsets)
			}
		})
	}
}

// A storage failure on a ranged or sniffed read is answered as the failure,
// with none of the headers of the answer it replaced.
func TestServeHostedFile_FailureBeforeTheStatus(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(r *hostedRig)
		header  http.Header
		want    error
	}{
		{"a missing object asked for by range", func(r *hostedRig) { r.file.Artifact.StorageKey = "reg-1/objects/missing" }, http.Header{"Range": {"bytes=4-9"}}, storage.ErrNotFound},
		{"storage down for a ranged read", func(r *hostedRig) { r.gw.Buckets = storagetest.Shared{Store: failingRangeStore{r.store.Store}} }, http.Header{"Range": {"bytes=4-9"}}, errStorageDown},
		{"storage down for a file of no stated type", func(r *hostedRig) {
			r.file.ContentType = ""
			r.gw.Buckets = storagetest.Shared{Store: failingRangeStore{r.store.Store}}
		}, nil, errStorageDown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newHostedRig(t)
			tc.prepare(r)
			rec := r.do(http.MethodGet, tc.header)
			if rec.Code != http.StatusTeapot || len(r.failures) != 1 || !errors.Is(r.failures[0], tc.want) {
				t.Fatalf("status = %d, failures = %v, want the renderer's answer to %v", rec.Code, r.failures, tc.want)
			}
			for _, h := range []string{"Content-Range", "ETag", "Accept-Ranges"} {
				if v := rec.Header().Get(h); v != "" {
					t.Fatalf("a failure kept %s: %q", h, v)
				}
			}
			if cl := rec.Header().Get("Content-Length"); cl != "" && cl != "6" {
				t.Fatalf("Content-Length = %q, not the failure body's", cl)
			}
			if rec.Body.String() != "failed" || len(r.meters) != 0 {
				t.Fatalf("body %q, meters %+v", rec.Body.String(), r.meters)
			}
		})
	}
}

var errStorageDown = errors.New("storage is down")

// failingRangeStore is a store whose reads, ranged or not, fail.
type failingRangeStore struct{ storage.Store }

func (failingRangeStore) Get(context.Context, string) (io.ReadCloser, error) {
	return nil, errStorageDown
}

func (failingRangeStore) GetRange(context.Context, string, int64) (io.ReadCloser, error) {
	return nil, errStorageDown
}
