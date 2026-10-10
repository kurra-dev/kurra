package s3

import (
	"bytes"
	"context"
	"fmt"
	"testing"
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
