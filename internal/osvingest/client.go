package osvingest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"sync/atomic"
	"time"
)

// osvBaseURL is OSV's public data bucket, served both over gs:// and
// plain HTTPS — see the OSV ingestion design §1/§9.
// https://google.github.io/osv.dev/data/ documents the exact paths this
// package builds against it: <base>/<ecosystem>/all.zip,
// <base>/<ecosystem>/modified_id.csv, <base>/<ecosystem>/<id>.json.
const osvBaseURL = "https://storage.googleapis.com/osv-vulnerabilities"

// osvUserAgent identifies kurra to OSV's bucket — good-citizenship
// practice against a shared public resource, not required for access.
const osvUserAgent = "kurra-osvingest/1.0 (+https://github.com/kurra-dev/kurra)"

const (
	// responseHeaderTimeout bounds the wait for a response to start.
	responseHeaderTimeout = 60 * time.Second
	// idleReadTimeout aborts a body download that delivers no bytes for this
	// long. A multi-hundred-megabyte archive has no fixed total time that is
	// right for every link, but a stalled one is always wrong.
	idleReadTimeout = 60 * time.Second
	// smallRequestTimeout bounds one whole small request (the modified-ID
	// list, one record).
	smallRequestTimeout = 2 * time.Minute
)

// newHTTPClient builds the *http.Client every worker in this package
// shares — no retry wrapper of its own: a failed fetch fails the River
// job, and River's own per-job-kind retry/backoff (see BootstrapArgs/
// DeltaSyncArgs' InsertOpts) already covers a transient GCS blip without
// this package reinventing that logic. There is no client-wide timeout:
// each request bounds itself (see openStream and openSmall).
func newHTTPClient() *http.Client {
	// A clone keeps the default proxy-from-environment behaviour.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = responseHeaderTimeout
	return &http.Client{Transport: transport}
}

// ecosystemURL is the bucket URL of file under an ecosystem's directory. The
// ecosystem name is escaped: some contain a space ("Rocky Linux").
func ecosystemURL(ecosystem, file string) string {
	return osvBaseURL + "/" + neturl.PathEscape(ecosystem) + "/" + neturl.PathEscape(file)
}

// newRequest builds a GET request against url with osvUserAgent set —
// every fetch in this package goes through this rather than
// http.NewRequestWithContext directly, so the header is never forgotten
// on a new call site.
func newRequest(ctx context.Context, url string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", osvUserAgent)
	return req, nil
}

// statusError is a non-200 response from the bucket.
type statusError struct {
	URL    string
	Status int
}

func (e *statusError) Error() string {
	return fmt.Sprintf("unexpected status %d for %s", e.Status, e.URL)
}

// permanent reports a client error that retrying will not fix; 408 and 429
// are the transient ones.
func (e *statusError) permanent() bool {
	return e.Status >= 400 && e.Status < 500 && e.Status != http.StatusRequestTimeout && e.Status != http.StatusTooManyRequests
}

func isPermanentStatus(err error) bool {
	var se *statusError
	return errors.As(err, &se) && se.permanent()
}

func isNotFound(err error) bool {
	var se *statusError
	return errors.As(err, &se) && se.Status == http.StatusNotFound
}

// openSmall starts a GET bounded by smallRequestTimeout in total. Closing the
// body releases the timeout; a non-200 response is a *statusError.
func openSmall(ctx context.Context, client *http.Client, url string) (io.ReadCloser, error) {
	ctx, cancel := context.WithTimeout(ctx, smallRequestTimeout)
	req, err := newRequest(ctx, url)
	if err != nil {
		cancel()
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		cancel()
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		cancel()
		return nil, &statusError{URL: url, Status: resp.StatusCode}
	}
	return &cancelOnClose{ReadCloser: resp.Body, cancel: cancel}, nil
}

type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelOnClose) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}

// openStream starts a GET whose body may take arbitrarily long as long as
// bytes keep arriving: a read that waits longer than idle for data cancels
// the request.
func openStream(ctx context.Context, client *http.Client, url string, idle time.Duration) (io.ReadCloser, error) {
	ctx, cancel := context.WithCancel(ctx)
	req, err := newRequest(ctx, url)
	if err != nil {
		cancel()
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		cancel()
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		cancel()
		return nil, &statusError{URL: url, Status: resp.StatusCode}
	}
	return newIdleBody(resp.Body, idle, cancel), nil
}

// errIdleTimeout is returned by a body whose watchdog fired.
var errIdleTimeout = errors.New("no data received before the idle timeout")

// idleBody arms a timer for the duration of each Read, so only time spent
// waiting on the network counts, not a slow consumer between reads.
type idleBody struct {
	body   io.ReadCloser
	idle   time.Duration
	timer  *time.Timer
	cancel context.CancelFunc
	fired  atomic.Bool
}

func newIdleBody(body io.ReadCloser, idle time.Duration, cancel context.CancelFunc) *idleBody {
	b := &idleBody{body: body, idle: idle, cancel: cancel}
	b.timer = time.AfterFunc(idle, b.fire)
	b.timer.Stop()
	return b
}

func (b *idleBody) fire() {
	b.fired.Store(true)
	b.cancel()
}

func (b *idleBody) Read(p []byte) (int, error) {
	b.timer.Reset(b.idle)
	n, err := b.body.Read(p)
	b.timer.Stop()
	if err != nil && !errors.Is(err, io.EOF) && b.fired.Load() {
		return n, fmt.Errorf("%w (%s)", errIdleTimeout, b.idle)
	}
	return n, err
}

func (b *idleBody) Close() error {
	b.timer.Stop()
	err := b.body.Close()
	b.cancel()
	return err
}
