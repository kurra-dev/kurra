package s3

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/credentials"

	"github.com/kurra-dev/kurra/internal/loadtest"
	"github.com/kurra-dev/kurra/internal/storage"
)

// BenchmarkStagedPutThenPromote measures what staging adds to a cold fetch: the
// write of the object (which a fetch pays with or without staging) and the
// server-side copy that publishes it. The copy is the cost of staging.
func BenchmarkStagedPutThenPromote(b *testing.B) {
	for _, mib := range []int{1, 16, 128} {
		b.Run(fmt.Sprintf("%dMiB", mib), func(b *testing.B) {
			s := liveStore(b)
			ctx := context.Background()
			payload := bytes.Repeat([]byte("x"), mib<<20)
			b.SetBytes(int64(len(payload)))
			b.Run("put", func(b *testing.B) {
				b.SetBytes(int64(len(payload)))
				for i := 0; b.Loop(); i++ {
					key := fmt.Sprintf("bench/put/%d/%d", mib, i)
					if _, err := s.Put(ctx, key, bytes.NewReader(payload)); err != nil {
						b.Fatal(err)
					}
					_ = s.Delete(ctx, key)
				}
			})
			b.Run("copy", func(b *testing.B) {
				src := fmt.Sprintf("bench/copy-src/%d", mib)
				if _, err := s.Put(ctx, src, bytes.NewReader(payload)); err != nil {
					b.Fatal(err)
				}
				b.Cleanup(func() { _ = s.Delete(ctx, src) })
				b.SetBytes(int64(len(payload)))
				for i := 0; b.Loop(); i++ {
					dst := fmt.Sprintf("bench/copy-dst/%d/%d", mib, i)
					if err := s.Copy(ctx, src, dst); err != nil {
						b.Fatal(err)
					}
					_ = s.Delete(ctx, dst)
				}
			})
			b.Run("copy_by_reading", func(b *testing.B) {
				src := fmt.Sprintf("bench/stream-src/%d", mib)
				if _, err := s.Put(ctx, src, bytes.NewReader(payload)); err != nil {
					b.Fatal(err)
				}
				b.Cleanup(func() { _ = s.Delete(ctx, src) })
				b.SetBytes(int64(len(payload)))
				for i := 0; b.Loop(); i++ {
					dst := fmt.Sprintf("bench/stream-dst/%d/%d", mib, i)
					// Promote deletes its source, so copy by reading directly.
					rc, err := s.Get(ctx, src)
					if err != nil {
						b.Fatal(err)
					}
					if _, err := s.Put(ctx, dst, rc); err != nil {
						b.Fatal(err)
					}
					_ = rc.Close()
					_ = s.Delete(ctx, dst)
				}
			})
		})
	}
}

// countingDoer counts the HTTP requests a store sends, retries included.
type countingDoer struct {
	next doer
	n    *loadtest.Counter
}

func (d countingDoer) Do(req *http.Request) (*http.Response, error) {
	d.n.Add(1)
	return d.next.Do(req)
}

// countedLiveStore is liveStore with every request it sends counted.
func countedLiveStore(b *testing.B) (*Store, *loadtest.Counter) {
	b.Helper()
	cfg := liveConfig(b)
	n := &loadtest.Counter{}
	pool := sharedClient()
	return newStore(storeParams{
		bucket: cfg.Bucket, region: cfg.Region, endpoint: cfg.Endpoint, forcePathStyle: true,
		creds:  credentials.NewStaticCredentialsProvider(cfg.AccessKeyID, cfg.SecretAccessKey, ""),
		client: &httpClient{std: countingDoer{pool.std, n}, slow: countingDoer{pool.slow, n}, shared: true},
	}), n
}

// publishTimer reports the mean time from the end of the checks to the
// object being readable under its key, as publish-ms.
type publishTimer struct{ total time.Duration }

func (p *publishTimer) since(start time.Time) { p.total += time.Since(start) }

func (p *publishTimer) report(b *testing.B) {
	b.ReportMetric(float64(p.total)/float64(time.Millisecond)/float64(b.N), "publish-ms")
}

// BenchmarkCommit measures a cold fetch's whole write to storage, from the
// first byte sent to the object readable under its key. put_promote is the
// staged write: a put to a staging key, then a stat, a server-side copy and a
// delete. commit is the write through Begin: parts sent as they come, then
// Commit. storage-requests/op counts every request sent; publish-ms is the
// part that runs after the checks.
func BenchmarkCommit(b *testing.B) {
	for _, mib := range []int{1, 16, 128} {
		b.Run(fmt.Sprintf("%dMiB", mib), func(b *testing.B) {
			s, requests := countedLiveStore(b)
			cleanup := liveStore(b)
			ctx := context.Background()
			payload := bytes.Repeat([]byte("x"), mib<<20)
			b.Run("put_promote", func(b *testing.B) {
				b.SetBytes(int64(len(payload)))
				var publish publishTimer
				requests.Reset()
				for i := 0; b.Loop(); i++ {
					key := fmt.Sprintf("bench/commit/%d/%d", mib, i)
					staged := fmt.Sprintf("bench/commit/%s/%d/%d", storage.StagingDir, mib, i)
					if _, err := s.Put(ctx, staged, bytes.NewReader(payload)); err != nil {
						b.Fatal(err)
					}
					start := time.Now()
					if err := storage.Promote(ctx, s, staged, key); err != nil {
						b.Fatal(err)
					}
					publish.since(start)
					b.StopTimer()
					_ = cleanup.Delete(ctx, key)
					b.StartTimer()
				}
				requests.ReportPerOp(b, "storage-requests/op")
				publish.report(b)
			})
			b.Run("commit", func(b *testing.B) {
				b.SetBytes(int64(len(payload)))
				var publish publishTimer
				requests.Reset()
				for i := 0; b.Loop(); i++ {
					key := fmt.Sprintf("bench/commit/%d/%d", mib, i)
					parts, err := commitPayload(ctx, s, key, payload, &publish)
					if err != nil {
						b.Fatal(err)
					}
					if want := (len(payload) + commitPartSize - 1) / commitPartSize; parts != want {
						b.Fatalf("%d parts, want %d", parts, want)
					}
					b.StopTimer()
					_ = cleanup.Delete(ctx, key)
					b.StartTimer()
				}
				requests.ReportPerOp(b, "storage-requests/op")
				publish.report(b)
			})
		})
	}
}

// commitPayload writes payload to key through Begin, sending its parts as a
// fill would and timing the Commit, and returns how many parts it sent.
func commitPayload(ctx context.Context, s *Store, key string, payload []byte, publish *publishTimer) (int, error) {
	p, err := s.Begin(ctx, key, int64(len(payload)))
	if err != nil {
		return 0, err
	}
	defer func() { _ = p.Abort(ctx) }()
	ps := p.PartSize()
	var wg sync.WaitGroup
	var errs []error
	var mu sync.Mutex
	n := 0
	for off := int64(0); off < int64(len(payload)); off += ps {
		n++
		num, size := n, min(ps, int64(len(payload))-off)
		wg.Go(func() {
			if err := p.Part(ctx, num, io.NewSectionReader(bytes.NewReader(payload), off, size), size); err != nil {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return n, err
	}
	start := time.Now()
	if _, err := p.Commit(ctx, n); err != nil {
		return n, err
	}
	publish.since(start)
	return n, nil
}
