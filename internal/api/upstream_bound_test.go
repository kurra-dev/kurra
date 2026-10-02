package api

import (
	"io"
	"net/http"
	"strings"
	"sync/atomic"
)

// roundTripFunc lets a test serve fake upstream responses without a listener.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// countingBody serves head, then (if endless) 'x' forever, counting every byte the consumer reads.
type countingBody struct {
	head    string
	endless bool
	read    atomic.Int64
	off     int
}

func (b *countingBody) Read(p []byte) (int, error) {
	n := 0
	if b.off < len(b.head) {
		n = copy(p, b.head[b.off:])
		b.off += n
	} else if b.endless {
		n = len(p)
		copy(p, strings.Repeat("x", n))
	} else {
		return 0, io.EOF
	}
	b.read.Add(int64(n))
	return n, nil
}

func (b *countingBody) Close() error { return nil }

// fakeUpstreamClient answers every request with status 200 and body, with no Content-Length.
func fakeUpstreamClient(body io.ReadCloser, header http.Header) *http.Client {
	return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if header == nil {
			header = http.Header{}
		}
		return &http.Response{StatusCode: http.StatusOK, Header: header, Body: body, ContentLength: -1, Request: r}, nil
	})}
}
