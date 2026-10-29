package cache

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/loadtest"
)

var benchBuf = sync.Pool{New: func() any { b := make([]byte, 32<<10); return &b }}

// BenchmarkIdleReader_FastBody streams a fast upstream body through the stall
// guard in 32 KiB reads: what watching an upstream for stalls costs a body
// that never comes close to stalling.
func BenchmarkIdleReader_FastBody(b *testing.B) {
	body := bytes.Repeat([]byte("x"), 4<<20)
	g := &Gateway{}
	for _, workers := range []int{1, 64} {
		b.Run(fmt.Sprintf("workers=%d", workers), func(b *testing.B) {
			b.SetBytes(int64(len(body)))
			loadtest.Run(b, workers, func(context.Context) error {
				rc := g.withIdleTimeout(io.NopCloser(bytes.NewReader(body)))
				bp := benchBuf.Get().(*[]byte)
				defer benchBuf.Put(bp)
				var err error
				for err == nil {
					_, err = rc.Read(*bp)
				}
				if errors.Is(err, io.EOF) {
					err = nil
				}
				return errors.Join(err, rc.Close())
			})
		})
	}
}
