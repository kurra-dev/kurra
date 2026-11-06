package homebrewpackage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

const (
	// MetadataHost publishes Homebrew's signed API files.
	MetadataHost = "formulae.brew.sh"
	// FormulaFile is the signed metadata of every homebrew/core formula.
	FormulaFile = "formula.jws.json"
	// DeploymentTenant is the tenant a deployment-wide metadata request is
	// accounted to in the gateway's rate limits and fair queue. It is not a
	// UUID, so it can never be a real tenant's.
	DeploymentTenant = "deployment:homebrew"

	metadataBase = "https://" + MetadataHost + "/api/"
	// maxMetadataBytes caps a file once decompressed: formula.jws.json is
	// about 35 MB.
	maxMetadataBytes = 128 << 20
)

// ErrMetadataTooLarge is returned for a file over the size cap.
var ErrMetadataTooLarge = errors.New("homebrew metadata file too large")

// MetadataFetch is one conditional fetch of a metadata file.
type MetadataFetch struct {
	// NotModified is true when the file still has the ETag asked about; Body
	// is then empty.
	NotModified  bool
	Body         []byte
	ETag         string
	LastModified time.Time
}

// MetadataClient fetches Homebrew's signed API files.
type MetadataClient struct {
	HTTP *http.Client
	// Call, when set, runs each request under the gateway's upstream
	// protections: the shared rate limits, backoff window and fair queue.
	Call func(ctx context.Context, do func(context.Context) error) error
	// BaseURL is where the files are, https://formulae.brew.sh/api/ when
	// empty. Tests point it elsewhere.
	BaseURL string
}

// MetadataUpstream is the registry.Adapter a metadata request is accounted
// to: its host is formulae.brew.sh. It fetches nothing itself.
type MetadataUpstream struct{}

func (MetadataUpstream) Name() string { return "homebrew" }

func (MetadataUpstream) UpstreamHost() string { return MetadataHost }

func (MetadataUpstream) Fetch(context.Context, registry.Artifact) (io.ReadCloser, error) {
	return nil, errors.New("homebrew: the metadata upstream is fetched through MetadataClient")
}

// Fetch gets file, sending etag as If-None-Match when it is not empty. A
// status other than 200 or 304 is a *registry.ErrUpstreamStatus, so a 429 or
// 503 opens the gateway's backoff window.
func (c *MetadataClient) Fetch(ctx context.Context, file, etag string) (MetadataFetch, error) {
	var body []byte
	f, err := c.FetchStream(ctx, file, etag, maxMetadataBytes, func(r io.Reader) error {
		var err error
		body, err = io.ReadAll(r)
		return err
	})
	f.Body = body
	return f, err
}

// FetchStream is Fetch for a file too large to hold whole: a 200's body,
// capped at limit bytes once decompressed, goes to consume, inside the call,
// and is not kept. A body over the cap fails consume's read with
// ErrMetadataTooLarge.
func (c *MetadataClient) FetchStream(ctx context.Context, file, etag string, limit int64, consume func(io.Reader) error) (MetadataFetch, error) {
	var out MetadataFetch
	do := func(ctx context.Context) error {
		var err error
		out, err = c.fetch(ctx, file, etag, limit, consume)
		return err
	}
	if c.Call != nil {
		return out, c.Call(ctx, do)
	}
	return out, do(ctx)
}

// cappedReader fails a read past limit bytes with ErrMetadataTooLarge.
type cappedReader struct {
	r     io.Reader
	left  int64
	file  string
	limit int64
}

func (c *cappedReader) Read(p []byte) (int, error) {
	if c.left <= 0 {
		var one [1]byte
		n, err := c.r.Read(one[:])
		if n > 0 {
			return 0, fmt.Errorf("%w: %s is over %d bytes", ErrMetadataTooLarge, c.file, c.limit)
		}
		return 0, err
	}
	if int64(len(p)) > c.left {
		p = p[:c.left]
	}
	n, err := c.r.Read(p)
	c.left -= int64(n)
	return n, err
}

func (c *MetadataClient) fetch(ctx context.Context, file, etag string, limit int64, consume func(io.Reader) error) (MetadataFetch, error) {
	base := c.BaseURL
	if base == "" {
		base = metadataBase
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+file, nil)
	if err != nil {
		return MetadataFetch{}, err
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return MetadataFetch{}, fmt.Errorf("homebrew: fetch %s: %w", file, err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusNotModified:
		return MetadataFetch{NotModified: true, ETag: etag, LastModified: lastModified(resp)}, nil
	case http.StatusOK:
	default:
		return MetadataFetch{}, registry.NewErrUpstreamStatus(registry.Artifact{Ecosystem: "homebrew", Path: file}, resp)
	}
	if err := consume(&cappedReader{r: resp.Body, left: limit, file: file, limit: limit}); err != nil {
		if errors.Is(err, ErrMetadataTooLarge) {
			return MetadataFetch{}, err
		}
		return MetadataFetch{}, fmt.Errorf("homebrew: read %s: %w", file, err)
	}
	return MetadataFetch{ETag: resp.Header.Get("ETag"), LastModified: lastModified(resp)}, nil
}

func lastModified(resp *http.Response) time.Time {
	t, err := http.ParseTime(resp.Header.Get("Last-Modified"))
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}
