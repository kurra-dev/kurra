package registry

import (
	"io"
	"net/http"
)

// SizedBody is a file's body that says how long it is, so the cache can size
// what holds it before the first byte arrives.
type SizedBody interface {
	io.ReadCloser
	// BodySize is the body's length, -1 when the upstream did not say.
	BodySize() int64
}

// WithSize returns resp's body, saying its Content-Length. The transport cuts
// a body short of it with an error, so a body never runs longer.
func WithSize(resp *http.Response) io.ReadCloser {
	return sizedBody{ReadCloser: resp.Body, size: resp.ContentLength}
}

type sizedBody struct {
	io.ReadCloser
	size int64
}

func (b sizedBody) BodySize() int64 { return b.size }

// BodySize is body's length when it says, else -1.
func BodySize(body io.Reader) int64 {
	if s, ok := body.(SizedBody); ok {
		return s.BodySize()
	}
	return -1
}
