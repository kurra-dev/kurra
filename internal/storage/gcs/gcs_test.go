package gcs

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

func TestConformance_Fake(t *testing.T) {
	f := newFakeGCS(t)
	storagetest.RunConformance(t, storagetest.Backend{
		Name:     "gcs-fake",
		NewStore: func(t *testing.T) storage.Store { return f.store(t) },
	})
}

// TestConformance_Live runs against a real bucket, reached by impersonating
// KURRA_TEST_GCS_SERVICE_ACCOUNT from this machine's Google credentials.
func TestConformance_Live(t *testing.T) {
	bucket, sa := os.Getenv("KURRA_TEST_GCS_BUCKET"), os.Getenv("KURRA_TEST_GCS_SERVICE_ACCOUNT")
	if bucket == "" || sa == "" {
		t.Skip("set KURRA_TEST_GCS_BUCKET and KURRA_TEST_GCS_SERVICE_ACCOUNT to run against a real bucket")
	}
	storagetest.RunConformance(t, storagetest.Backend{
		Name: "gcs",
		NewStore: func(t *testing.T) storage.Store {
			s, err := New(t.Context(), Config{Bucket: bucket, ServiceAccount: sa})
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			t.Cleanup(s.CloseIdleConnections)
			return s
		},
	})
}

func TestNew_RequiresBucketAndAccount(t *testing.T) {
	if _, err := New(t.Context(), Config{Bucket: "b"}); err == nil {
		t.Error("New without a service account succeeded")
	}
}

func TestETagMatchesAcrossCommitStatAndGet(t *testing.T) {
	s := newFakeGCS(t).store(t)
	p, err := s.Begin(t.Context(), "a/two-parts.bin", 2*minCommitPartSize)
	if err != nil {
		t.Fatal(err)
	}
	part := bytes.Repeat([]byte{7}, minCommitPartSize)
	for n := 2; n >= 1; n-- {
		if err := p.Part(t.Context(), n, bytes.NewReader(part), int64(len(part))); err != nil {
			t.Fatalf("part %d: %v", n, err)
		}
	}
	info, err := p.Commit(t.Context(), 2)
	if err != nil {
		t.Fatal(err)
	}
	st, err := s.Stat(t.Context(), "a/two-parts.bin")
	if err != nil {
		t.Fatal(err)
	}
	rc, err := s.Get(t.Context(), "a/two-parts.bin")
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	got, _ := storage.InfoOf(rc)
	if info.ETag == "" || info.ETag != st.ETag || st.ETag != got.ETag || info.Size != 2*minCommitPartSize {
		t.Fatalf("commit %+v, stat %+v, get %+v: want one ETag and the full size", info, st, got)
	}
}

func TestSweeperListsAndAbortsUploads(t *testing.T) {
	f := newFakeGCS(t)
	s := f.store(t)
	p, err := s.Begin(t.Context(), "sweep/x.bin", 2*minCommitPartSize)
	if err != nil {
		t.Fatal(err)
	}
	part := bytes.Repeat([]byte{1}, minCommitPartSize)
	if err := p.Part(t.Context(), 2, bytes.NewReader(part), int64(len(part))); err != nil {
		t.Fatal(err)
	}
	page, err := s.ListIncompleteUploads(t.Context(), "sweep/", "", time.Now().Add(time.Minute))
	if err != nil || len(page.Uploads) != 1 || page.Uploads[0].Key != "sweep/x.bin" {
		t.Fatalf("list = %+v, %v; want the one upload", page, err)
	}
	if page, _ := s.ListIncompleteUploads(t.Context(), "sweep/", "", time.Now().Add(-time.Hour)); len(page.Uploads) != 0 {
		t.Errorf("an upload newer than olderThan was listed: %+v", page)
	}
	if err := s.AbortUpload(t.Context(), "sweep/x.bin", page.Uploads[0].UploadID); err != nil {
		t.Fatal(err)
	}
	if err := s.AbortUpload(t.Context(), "sweep/x.bin", page.Uploads[0].UploadID); err != nil {
		t.Errorf("a second abort = %v, want nil", err)
	}
	if n := f.uploadCount(); n != 0 {
		t.Errorf("%d uploads left after abort", n)
	}
}

func TestFailedPartLeavesNothing(t *testing.T) {
	f := newFakeGCS(t)
	s := f.store(t)
	p, err := s.Begin(t.Context(), "fail/x.bin", 2*minCommitPartSize)
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.failParts = true
	f.mu.Unlock()
	part := bytes.Repeat([]byte{1}, minCommitPartSize)
	if err := p.Part(t.Context(), 2, bytes.NewReader(part), int64(len(part))); err == nil {
		t.Fatal("a refused part succeeded")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := p.Abort(ctx); err != nil {
		t.Fatalf("Abort on a cancelled context = %v; the abort must still be sent", err)
	}
	if n := f.uploadCount(); n != 0 {
		t.Errorf("%d uploads left after abort", n)
	}
	if _, err := s.Stat(t.Context(), "fail/x.bin"); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("Stat = %v, want not found", err)
	}
}

func TestReadIdleTimeout(t *testing.T) {
	pr, pw := io.Pipe()
	t.Cleanup(func() { _ = pw.Close() })
	rt := idleReads(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: pr}, nil
	}), 20*time.Millisecond)
	req, _ := http.NewRequest(http.MethodGet, "http://x/", nil)
	resp, err := rt.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resp.Body.Read(make([]byte, 1)); !errors.Is(err, storage.ErrReadStalled) {
		t.Fatalf("read = %v, want ErrReadStalled", err)
	}
}
