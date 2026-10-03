package terraform

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

// countingBody serves head, then (if endless) 'x' forever, counting bytes read.
type countingBody struct {
	head    string
	endless bool
	off     int
	read    atomic.Int64
}

func (b *countingBody) Read(p []byte) (int, error) {
	n := 0
	switch {
	case b.off < len(b.head):
		n = copy(p, b.head[b.off:])
		b.off += n
	case b.endless:
		n = len(p)
		copy(p, strings.Repeat("x", n))
	default:
		return 0, io.EOF
	}
	b.read.Add(int64(n))
	return n, nil
}

func (b *countingBody) Close() error { return nil }

func adapterServing(body *countingBody, limit int64) *Adapter {
	return &Adapter{
		MaxFetchBytes: limit,
		Client: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: body, ContentLength: -1, Request: r}, nil
		})},
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestAdapterGet_EndlessBodyStopsNearLimit covers that SHASUMS, its
// signature and download-metadata reads stop near the cap and fail.
func TestAdapterGet_EndlessBodyStopsNearLimit(t *testing.T) {
	const limit = 4096
	body := &countingBody{head: "abc", endless: true}
	_, err := adapterServing(body, limit).get(context.Background(), "http://upstream.invalid/SHA256SUMS", nil)
	if !errors.Is(err, registry.ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
	if got := body.read.Load(); got > limit+64<<10 {
		t.Fatalf("read %d bytes of an endless body, want a stop near the %d byte cap", got, limit)
	}
}

func TestAdapterGet_AtLimitStillWorks(t *testing.T) {
	const limit = 4096
	got, err := adapterServing(&countingBody{head: strings.Repeat("y", limit)}, limit).get(context.Background(), "http://upstream.invalid/SHA256SUMS", nil)
	if err != nil || len(got) != limit {
		t.Fatalf("len = %d, err = %v, want %d bytes and no error", len(got), err, limit)
	}
}

// A version list, discovery or download-metadata document that outgrows the
// cap is an error, and an endless body is cut off near it.
func TestFetchMetadata_EndlessBodyStopsNearLimit(t *testing.T) {
	const limit = 4096
	body := &countingBody{head: `{"versions":[`, endless: true}
	a := adapterServing(body, 0).WithServices("http://upstream.invalid/v1/providers", "")
	a.MaxMetadataBytes = limit
	_, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: ProviderName("acme", "widget"), Path: VersionsPath}, nil, "")
	if !errors.Is(err, registry.ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
	if got := body.read.Load(); got > limit+64<<10 {
		t.Fatalf("read %d bytes of an endless body, want a stop near the %d byte cap", got, limit)
	}
}
