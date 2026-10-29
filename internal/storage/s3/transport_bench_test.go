package s3

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/loadtest"
)

// newS3ish serves GetObject for any key with body, counting the connections
// clients open to it.
func newS3ish(tb testing.TB, body []byte) (*httptest.Server, *loadtest.Counter) {
	tb.Helper()
	conns := &loadtest.Counter{}
	modified := time.Unix(1700000000, 0).UTC().Format(http.TimeFormat)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		h := w.Header()
		h.Set("Content-Length", strconv.Itoa(len(body)))
		h.Set("ETag", `"bench"`)
		h.Set("Last-Modified", modified)
		_, _ = w.Write(body)
	}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			conns.Add(1)
		}
	}
	srv.Start()
	tb.Cleanup(srv.Close)
	return srv, conns
}

// BenchmarkStoreGet_Concurrent reads one object through the store from many
// clients at once, as concurrent downloads of a tenant's files do. A pool too
// small for the concurrency closes connections it cannot keep and dials new
// ones: new-conns/op is how many each read paid for.
func BenchmarkStoreGet_Concurrent(b *testing.B) {
	body := bytes.Repeat([]byte("x"), 4<<10)
	for _, workers := range []int{16, 64, 256} {
		b.Run(fmt.Sprintf("workers=%d", workers), func(b *testing.B) {
			srv, conns := newS3ish(b, body)
			s, err := New(context.Background(), Config{
				Bucket: "bench", Region: "us-east-1", Endpoint: srv.URL, ForcePathStyle: true,
				AccessKeyID: "x", SecretAccessKey: "y",
			})
			if err != nil {
				b.Fatal(err)
			}
			get := func(ctx context.Context) error {
				rc, err := s.Get(ctx, "obj")
				if err != nil {
					return err
				}
				_, err = io.Copy(io.Discard, rc)
				return errors.Join(err, rc.Close())
			}
			// Fill the pool to the concurrency first, so the count is the
			// steady state rather than the warm-up.
			warm := make(chan error, workers)
			for range workers {
				go func() { warm <- get(context.Background()) }()
			}
			for range workers {
				if err := <-warm; err != nil {
					b.Fatal(err)
				}
			}
			conns.Reset()
			loadtest.Run(b, workers, get)
			conns.ReportPerOp(b, "new-conns/op")
		})
	}
}
