// Package pypi is a registry.Adapter for the files of a PyPI mirror and a
// registry.MetadataAdapter for its simple-index pages. A mirror's index lives
// at the registry's upstream URL, but the files an index lists can be on any
// host (pypi.org lists files.pythonhosted.org), so a file artifact's Path
// carries its own origin: "<scheme>/<host>/<path on that host>". Request
// parsing and the rewriting of index pages live in internal/api's pypi.go.
package pypi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/kurra-dev/kurra/internal/registry"
)

const defaultUpstream = "https://pypi.org"

// indexAccept asks for PEP 691 JSON first, then either HTML form: an upstream
// that only speaks PEP 503 (GitLab, devpi) answers in HTML.
const indexAccept = "application/vnd.pypi.simple.v1+json, application/vnd.pypi.simple.v1+html;q=0.2, text/html;q=0.1"

// ErrFileHostNotAllowed is returned for a file on a host other than the
// upstream's that the upstream's own index does not name.
var ErrFileHostNotAllowed = errors.New("pypi: file host is not served by this registry")

// Adapter fetches simple-index pages from Upstream and package files from
// the hosts those pages name.
type Adapter struct {
	// Upstream is the registry's upstream URL; its index is
	// <Upstream>/simple/<name>/.
	Upstream string
	Client   *http.Client
	// MaxMetadataBytes caps a buffered index page; zero means registry.DefaultMaxMetadataBytes.
	MaxMetadataBytes int64
	// AllowFileHost decides whether a file on origin ("scheme://host") may be
	// fetched when it is not on the upstream's own host: the mirror checks
	// that the project's index names it. Nil refuses every such host.
	AllowFileHost func(ctx context.Context, origin string) (bool, error)
}

// New returns an Adapter pointed at the public PyPI.
func New() *Adapter {
	return &Adapter{Upstream: defaultUpstream, Client: http.DefaultClient}
}

// NewForUpstream returns an Adapter for a mirror registry's own upstream,
// fetching through client.
func NewForUpstream(upstream string, client *http.Client) *Adapter {
	if client == nil {
		client = http.DefaultClient
	}
	return &Adapter{Upstream: strings.TrimRight(upstream, "/"), Client: client}
}

func (a *Adapter) metadataLimit() int64 {
	if a.MaxMetadataBytes > 0 {
		return a.MaxMetadataBytes
	}
	return registry.DefaultMaxMetadataBytes
}

// Name implements registry.Adapter.
func (a *Adapter) Name() string { return "pypi" }

// UpstreamHost implements cache.upstreamHoster: the upstream's host, so each
// mirror's upstream has its own rate-limit bucket instead of one shared by
// every PyPI registry.
func (a *Adapter) UpstreamHost() string {
	u, err := url.Parse(a.Upstream)
	if err != nil || u.Host == "" {
		return a.Upstream
	}
	return u.Host
}

// IndexURL is the upstream URL of name's index page.
func (a *Adapter) IndexURL(name string) string {
	return fmt.Sprintf("%s/simple/%s/", a.Upstream, name)
}

// Fetch implements registry.Adapter.
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	return a.fetch(ctx, art, nil)
}

// FetchWithCredential implements registry.CredentialedAdapter, attaching a
// tenant-supplied credential instead of fetching anonymously.
func (a *Adapter) FetchWithCredential(ctx context.Context, art registry.Artifact, cred registry.Credential) (io.ReadCloser, error) {
	return a.fetch(ctx, art, &cred)
}

// splitFilePath splits "<scheme>/<host>/<path>" into the file's origin and
// its URL path.
func splitFilePath(p string) (scheme, host, rest string, ok bool) {
	scheme, p, ok = strings.Cut(strings.TrimPrefix(p, "/"), "/")
	if !ok || (scheme != "http" && scheme != "https") {
		return "", "", "", false
	}
	host, rest, ok = strings.Cut(p, "/")
	if !ok || host == "" || rest == "" {
		return "", "", "", false
	}
	for _, seg := range strings.Split(rest, "/") {
		if seg == ".." || seg == "." {
			return "", "", "", false
		}
	}
	return scheme, host, rest, true
}

// credentialPath reports whether the file path rest ("a/b/c", no leading
// slash) lies at or below indexBase on a segment boundary and has no
// spelling a server could read as another path: a percent escape, a
// backslash, or a path parameter (";" makes "..;" a dot segment on
// Tomcat-based servers). Case-sensitive on purpose: a server that folds case
// simply gets no credential. A root upstream covers every path.
func credentialPath(rest, indexBase string) bool {
	if strings.ContainsAny(rest, "%;\\") {
		return false
	}
	p, base := "/"+rest, strings.TrimRight(indexBase, "/")
	return base == "" || p == base || strings.HasPrefix(p, base+"/")
}

func (a *Adapter) fetch(ctx context.Context, art registry.Artifact, cred *registry.Credential) (io.ReadCloser, error) {
	scheme, host, rest, ok := splitFilePath(art.Path)
	if !ok {
		return nil, &registry.ErrUpstreamStatus{Artifact: art, StatusCode: http.StatusNotFound}
	}
	target := url.URL{Scheme: scheme, Host: host, Path: "/" + rest}
	upstream, err := url.Parse(a.Upstream)
	if err != nil {
		return nil, err
	}
	sameHost := strings.EqualFold(scheme, upstream.Scheme) && strings.EqualFold(host, upstream.Host)
	// The credential belongs to the index it authenticates: on the
	// upstream's own host it goes only to files below the upstream's path (a
	// shared Artifactory or Nexus serves other repositories next to it).
	// Anything else on that host is treated like a file host the index names.
	if sameHost && cred != nil && !credentialPath(rest, upstream.Path) {
		sameHost = false
	}
	if !sameHost {
		allowed := false
		if a.AllowFileHost != nil {
			if allowed, err = a.AllowFileHost(ctx, strings.ToLower(scheme+"://"+host)); err != nil {
				return nil, err
			}
		}
		if !allowed {
			return nil, &registry.ErrUpstreamStatus{Artifact: art, StatusCode: http.StatusNotFound}
		}
		// The credential belongs to the index host; a file host the index
		// names is fetched without it.
		cred = nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, err
	}
	if cred != nil {
		registry.ApplyCredential(req, *cred)
	}

	resp, err := a.Client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, registry.NewErrUpstreamStatus(art, resp)
	}
	return resp.Body, nil
}

// FetchMetadata implements registry.MetadataAdapter, fetching art.Name's
// simple-index page in whichever of the PEP 691 JSON or PEP 503 HTML forms
// the upstream offers; the response's content type says which.
func (a *Adapter) FetchMetadata(ctx context.Context, art registry.Artifact, cred *registry.Credential, etag string) (registry.MetadataResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.IndexURL(art.Name), nil)
	if err != nil {
		return registry.MetadataResult{}, err
	}
	req.Header.Set("Accept", indexAccept)
	if cred != nil {
		registry.ApplyCredential(req, *cred)
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}

	resp, err := a.Client.Do(req)
	if err != nil {
		return registry.MetadataResult{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotModified {
		return registry.MetadataResult{StatusCode: http.StatusNotModified, NotModified: true}, nil
	}

	body, err := registry.ReadAllBounded(resp.Body, resp.ContentLength, a.metadataLimit())
	if err != nil {
		return registry.MetadataResult{}, err
	}
	return registry.MetadataResult{StatusCode: resp.StatusCode, Body: body, ContentType: resp.Header.Get("Content-Type"), ETag: resp.Header.Get("ETag")}, nil
}

// existsBodyLimit bounds how much of a probe response is read before the
// connection is dropped; the body itself is not used.
const existsBodyLimit = 32 << 10

// Exists implements registry.ExistenceAdapter with the project's index
// request (GET {upstream}/simple/{name}/) in the same negotiation as a mirror
// fetch. 200 is found, 404 is not found; any other status is an
// *registry.ErrUpstreamStatus.
func (a *Adapter) Exists(ctx context.Context, art registry.Artifact, cred *registry.Credential) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.IndexURL(url.PathEscape(art.Name)), nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Accept", indexAccept)
	if cred != nil {
		registry.ApplyCredential(req, *cred)
	}
	resp, err := a.Client.Do(req)
	if err != nil {
		return false, err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.CopyN(io.Discard, resp.Body, existsBodyLimit)

	switch resp.StatusCode {
	case http.StatusOK:
		return true, nil
	case http.StatusNotFound:
		return false, nil
	}
	return false, registry.NewErrUpstreamStatus(art, resp)
}

var (
	_ registry.Adapter             = (*Adapter)(nil)
	_ registry.CredentialedAdapter = (*Adapter)(nil)
	_ registry.MetadataAdapter     = (*Adapter)(nil)
	_ registry.ExistenceAdapter    = (*Adapter)(nil)
)
