package s3

import (
	"net"
	"net/http"
	"sync"
	"time"

	awsmiddleware "github.com/aws/aws-sdk-go-v2/aws/middleware"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
)

// Storage connections are pooled for concurrent streams: many downloads of a
// tenant's files run at once against one endpoint, and a pool smaller than
// that closes the connections it cannot keep and dials (and handshakes) new
// ones for the next requests.
const (
	maxIdleConnsPerHost   = 256
	maxIdleConns          = 1024
	idleConnTimeout       = 90 * time.Second
	dialTimeout           = 5 * time.Second
	tlsHandshakeTimeout   = 10 * time.Second
	expectContinueTimeout = time.Second
	// responseHeaderTimeout is how long storage may take to start answering
	// a request once it has been sent; the body has no limit.
	responseHeaderTimeout = 60 * time.Second
)

// slowHeaderOps are the operations a backend may answer only once a
// server-side job has finished: a copy, and assembling a multipart upload.
// AWS sends their 200 at once and keeps the connection alive until the job is
// done, but an S3-compatible backend need not, so they have no header timeout.
var slowHeaderOps = map[string]bool{
	"CopyObject":              true,
	"UploadPartCopy":          true,
	"CompleteMultipartUpload": true,
}

type doer interface {
	Do(*http.Request) (*http.Response, error)
}

// httpClient sends each S3 call through std, or slow for slowHeaderOps.
type httpClient struct {
	std, slow doer
	// shared is a pool other stores use too, which no one store closes.
	shared bool
}

func (c *httpClient) Do(req *http.Request) (*http.Response, error) {
	if slowHeaderOps[awsmiddleware.GetOperationName(req.Context())] {
		return c.slow.Do(req)
	}
	return c.std.Do(req)
}

// defaultReadIdleTimeout is how long a read of a GET body may wait for
// storage to send more before it fails.
const defaultReadIdleTimeout = 30 * time.Second

// readDeadline gives the body of every GET response a rolling read
// deadline: a Read that waits idle longer than idle fails with
// storage.ErrReadStalled and closes the connection. The deadline runs only
// inside a Read of the body, so a connection waiting for a response or idle
// in the pool, and the response of any upload, copy or completion (none of
// which is a GET), never carry it.
type readDeadline struct {
	next doer
	idle time.Duration
}

func (r readDeadline) Do(req *http.Request) (*http.Response, error) {
	resp, err := r.next.Do(req)
	if err == nil && req.Method == http.MethodGet {
		resp.Body = registry.NewIdleBody(resp.Body, r.idle, storage.ErrReadStalled)
	}
	return resp, err
}

func (c *httpClient) closeIdle() {
	if c.shared {
		return
	}
	for _, d := range []doer{c.std, c.slow} {
		if ic, ok := d.(interface{ CloseIdleConnections() }); ok {
			ic.CloseIdleConnections()
		}
	}
}

func tune(headerTimeout time.Duration) func(*http.Transport) {
	return func(tr *http.Transport) {
		tr.MaxIdleConns = maxIdleConns
		tr.MaxIdleConnsPerHost = maxIdleConnsPerHost
		tr.IdleConnTimeout = idleConnTimeout
		tr.TLSHandshakeTimeout = tlsHandshakeTimeout
		tr.ExpectContinueTimeout = expectContinueTimeout
		tr.ResponseHeaderTimeout = headerTimeout
	}
}

// sharedClient is the pool of every store whose endpoint needs no dial guard
// (AWS's own, for an assumed role). Such a dial carries no per-request policy
// and SigV4 signs every request, so a pooled connection holds nothing of the
// tenant it was opened for, and one pool per process serves every endpoint.
// Built on the SDK's own client, it keeps the SDK's TLS and redirect rules.
var sharedClient = sync.OnceValue(func() *httpClient {
	build := func(headerTimeout time.Duration) doer {
		return awshttp.NewBuildableClient().
			WithDialerOptions(func(d *net.Dialer) { d.Timeout, d.Control = dialTimeout, registry.DialControl }).
			WithTransportOptions(tune(headerTimeout))
	}
	return &httpClient{std: build(responseHeaderTimeout), slow: build(0), shared: true}
})

// guardedClient is the pool of one store whose tenant-supplied endpoint is
// re-checked at every dial. It is never shared: whether an address may be
// dialed can depend on the request (an organization's private-network
// allowlist rides on its context), and a pooled connection reused under
// another tenant's request would skip that check.
func guardedClient(allowPrivate bool) *httpClient {
	build := func(headerTimeout time.Duration) doer {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tune(headerTimeout)(tr)
		c := &http.Client{Transport: tr}
		if allowPrivate {
			tr.DialContext = registry.PrivateAwareDialContext(dialTimeout)
			c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		} else {
			tr.DialContext = registry.SafeDialContext(dialTimeout)
			c.CheckRedirect = registry.CheckSafeRedirect
		}
		return c
	}
	return &httpClient{std: build(responseHeaderTimeout), slow: build(0)}
}

func clientFor(n storeNetwork) *httpClient {
	if n.restrict {
		return guardedClient(n.allowPrivate)
	}
	return sharedClient()
}
