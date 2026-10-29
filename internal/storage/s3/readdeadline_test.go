package s3

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/kurra-dev/kurra/internal/storage"
)

func readIdleStore(t *testing.T, srv *httptest.Server, idle time.Duration) *Store {
	t.Helper()
	s, err := New(context.Background(), Config{
		Bucket: "b", Region: "us-east-1", Endpoint: srv.URL, ForcePathStyle: true,
		AccessKeyID: "x", SecretAccessKey: "y", ReadIdleTimeout: idle,
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// trickleS3 answers a GET with a body of n bytes, one every gap, after the
// first; stall instead stops after the first byte until the client goes.
func trickleS3(t *testing.T, n int, gap time.Duration, stall bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(n))
		w.Header().Set("ETag", `"e"`)
		for i := range n {
			if i > 0 {
				if stall {
					<-r.Context().Done()
					return
				}
				time.Sleep(gap)
			}
			_, _ = w.Write([]byte{'x'})
			w.(http.Flusher).Flush()
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// Storage that sends the headers and then stops sending the body fails the
// read at the read idle timeout instead of holding it for ever.
func TestStore_AStalledGetBodyFailsAtTheReadIdleTimeout(t *testing.T) {
	s := readIdleStore(t, trickleS3(t, 10, 0, true), 100*time.Millisecond)
	for _, get := range []func() (io.ReadCloser, error){
		func() (io.ReadCloser, error) { return s.Get(context.Background(), "k") },
		func() (io.ReadCloser, error) { return s.GetRange(context.Background(), "k", 1) },
	} {
		rc, err := get()
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		_, err = io.ReadAll(rc)
		_ = rc.Close()
		if !errors.Is(err, storage.ErrReadStalled) {
			t.Fatalf("got %v, want storage.ErrReadStalled", err)
		}
		if took := time.Since(start); took > 2*time.Second {
			t.Fatalf("the stalled read took %v", took)
		}
		var term interface{ TransferTerminator() string }
		if !errors.As(err, &term) || term.TransferTerminator() != "storage_timeout" {
			t.Fatal("a stalled read must name storage as the terminator")
		}
	}
}

// A body that keeps coming, however slowly, is read to the end: the deadline
// is per read, not for the whole body.
func TestStore_ASlowButProgressingGetBodyCompletes(t *testing.T) {
	s := readIdleStore(t, trickleS3(t, 8, 40*time.Millisecond, false), 100*time.Millisecond)
	rc, err := s.Get(context.Background(), "k")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rc.Close() }()
	b, err := io.ReadAll(rc)
	if err != nil || len(b) != 8 {
		t.Fatalf("read %d bytes, %v; want all 8", len(b), err)
	}
}

// A slow consumer does not trip the deadline: it runs only while a read
// waits on storage.
func TestStore_ASlowReaderOfAGetBodyIsNotCutOff(t *testing.T) {
	s := readIdleStore(t, trickleS3(t, 4, 0, false), 50*time.Millisecond)
	rc, err := s.Get(context.Background(), "k")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rc.Close() }()
	var got int
	buf := make([]byte, 1)
	for {
		time.Sleep(100 * time.Millisecond)
		n, err := rc.Read(buf)
		got += n
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("after %d bytes: %v", got, err)
		}
	}
	if got != 4 {
		t.Fatalf("read %d bytes, want 4", got)
	}
}

// Uploads, copies and multipart completions never carry the read deadline:
// storage that takes far longer than it to answer one, after taking the
// request body, and then to send the answer's body, is waited for.
func TestStore_WritesAreNotBoundByTheReadDeadline(t *testing.T) {
	const slow = 300 * time.Millisecond
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Length", "3")
			return
		}
		time.Sleep(slow)
		w.Header().Set("ETag", `"e"`)
		var body string
		switch {
		case r.Method == http.MethodPut && r.Header.Get("X-Amz-Copy-Source") != "":
			body = `<CopyObjectResult><ETag>"e"</ETag></CopyObjectResult>`
		case r.Method == http.MethodPost:
			body = `<CompleteMultipartUploadResult><ETag>"e"</ETag></CompleteMultipartUploadResult>`
		default:
			return
		}
		// The answer's body begins, then pauses, as AWS's keep-alive
		// whitespace does while a server-side job runs.
		_, _ = io.WriteString(w, " ")
		w.(http.Flusher).Flush()
		time.Sleep(slow)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	s := readIdleStore(t, srv, 50*time.Millisecond)
	ctx := context.Background()
	if _, err := s.Put(ctx, "k", strings.NewReader("abc")); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if err := s.Copy(ctx, "k", "k2"); err != nil {
		t.Fatalf("Copy: %v", err)
	}
	if _, err := s.client.CompleteMultipartUpload(ctx, &awss3.CompleteMultipartUploadInput{
		Bucket: aws.String(s.bucket), Key: aws.String("k"), UploadId: aws.String("u"),
	}); err != nil {
		t.Fatalf("CompleteMultipartUpload: %v", err)
	}
}

// A pooled connection idle for longer than the read deadline is still there
// for the next read: the deadline is never armed while it sits in the pool.
func TestStore_AnIdlePooledConnectionOutlivesTheReadDeadline(t *testing.T) {
	srv, w := watchedS3(t)
	s := readIdleStore(t, srv, 50*time.Millisecond)
	readOnce(t, s)
	time.Sleep(300 * time.Millisecond)
	readOnce(t, s)
	if w.opened.Load() != 1 || w.closed.Load() != 0 {
		t.Fatalf("opened %d, closed %d: the idle connection must be reused", w.opened.Load(), w.closed.Load())
	}
}
