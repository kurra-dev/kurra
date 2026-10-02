package registry

import (
	"errors"
	"fmt"
	"io"
)

// DefaultMaxMetadataBytes caps a buffered metadata body; above npmjs's 100 MB packument ceiling (UP-NPM-08).
const DefaultMaxMetadataBytes int64 = 128 << 20

// ErrTooLarge reports a body past its byte limit; callers map it to 502 (upstream) or 413 (request).
var ErrTooLarge = errors.New("body exceeds size limit")

// ReadAllBounded reads r fully, rejecting early when contentLength (-1 if unknown) or the bytes read exceed limit.
func ReadAllBounded(r io.Reader, contentLength, limit int64) ([]byte, error) {
	if contentLength > limit {
		return nil, fmt.Errorf("%w: content length %d > %d", ErrTooLarge, contentLength, limit)
	}
	return io.ReadAll(NewBoundedReader(r, limit))
}

// NewBoundedReader streams r and fails with ErrTooLarge once more than limit bytes are read.
func NewBoundedReader(r io.Reader, limit int64) io.Reader {
	return &boundedReader{r: r, remaining: limit, limit: limit}
}

type boundedReader struct {
	r         io.Reader
	remaining int64
	limit     int64
}

func (b *boundedReader) Read(p []byte) (int, error) {
	if b.remaining < 0 {
		return 0, fmt.Errorf("%w: limit %d", ErrTooLarge, b.limit)
	}
	// Read one byte past the limit so an exactly-limit body still ends in a clean EOF.
	if int64(len(p)) > b.remaining+1 {
		p = p[:b.remaining+1]
	}
	n, err := b.r.Read(p)
	b.remaining -= int64(n)
	if b.remaining < 0 {
		return n + int(b.remaining), fmt.Errorf("%w: limit %d", ErrTooLarge, b.limit)
	}
	return n, err
}
