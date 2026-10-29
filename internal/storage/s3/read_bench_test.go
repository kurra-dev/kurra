package s3

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/loadtest"
)

// readBuf is a reusable 32 KiB copy buffer, the size a delivery copies in.
var readBuf = sync.Pool{New: func() any { b := make([]byte, 32<<10); return &b }}

// drain reads rc to its end through a pooled buffer and closes it.
func drain(rc io.ReadCloser) error {
	bp := readBuf.Get().(*[]byte)
	defer readBuf.Put(bp)
	var err error
	for err == nil {
		_, err = rc.Read(*bp)
	}
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return errors.Join(err, rc.Close())
}

func benchStore(b *testing.B, endpoint string, tweak func(*Config)) *Store {
	b.Helper()
	cfg := Config{
		Bucket: "bench", Region: "us-east-1", Endpoint: endpoint, ForcePathStyle: true,
		AccessKeyID: "x", SecretAccessKey: "y",
	}
	if tweak != nil {
		tweak(&cfg)
	}
	s, err := New(context.Background(), cfg)
	if err != nil {
		b.Fatal(err)
	}
	return s
}

// BenchmarkStoreGet_1MiB streams 1 MiB objects from storage from many clients
// at once, as concurrent cache hits do: what reading a storage body costs per
// read and in the tail.
func BenchmarkStoreGet_1MiB(b *testing.B) {
	body := bytes.Repeat([]byte("x"), 1<<20)
	for _, workers := range []int{1, 16, 64, 256} {
		b.Run(fmt.Sprintf("workers=%d", workers), func(b *testing.B) {
			srv, _ := newS3ish(b, body)
			s := benchStore(b, srv.URL, nil)
			b.SetBytes(int64(len(body)))
			loadtest.Run(b, workers, func(ctx context.Context) error {
				rc, err := s.Get(ctx, "obj")
				if err != nil {
					return err
				}
				return drain(rc)
			})
		})
	}
}

// stalledOpBound bounds one read in BenchmarkStoreGet_StalledStorage, so a
// read nothing else ends still lets the benchmark finish.
const stalledOpBound = 2 * time.Second

// stalledStorageConfig is the store configuration the stalled-storage
// benchmark reads with: a read idle timeout short enough to run in seconds.
func stalledStorageConfig(c *Config) { c.ReadIdleTimeout = 100 * time.Millisecond }

// BenchmarkStoreGet_StalledStorage reads from storage that, for one read in
// eight, sends the headers and part of the body and then stops while keeping
// the connection open. errors/op is the share of reads that failed; p99 and
// max are how long a stalled read held its caller.
func BenchmarkStoreGet_StalledStorage(b *testing.B) {
	const size = 64 << 10
	body := bytes.Repeat([]byte("x"), size)
	var n atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(size))
		w.Header().Set("ETag", `"bench"`)
		if n.Add(1)%8 != 0 {
			_, _ = w.Write(body)
			return
		}
		_, _ = w.Write(body[:1<<10])
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	b.Cleanup(srv.Close)
	s := benchStore(b, srv.URL, stalledStorageConfig)
	loadtest.Run(b, 16, func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, stalledOpBound)
		defer cancel()
		rc, err := s.Get(ctx, "obj")
		if err != nil {
			return err
		}
		return drain(rc)
	})
}
