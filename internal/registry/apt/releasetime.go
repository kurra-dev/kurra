package apt

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

var _ registry.ReleaseTimeAdapter = (*Adapter)(nil)

// ReleaseTimeAuthority implements registry.ReleaseTimeAdapter: the time is the
// repository's file modification time.
func (a *Adapter) ReleaseTimeAuthority() registry.TimeAuthority { return registry.TimeByRepository }

// ReleaseVersion implements registry.ReleaseTimeAdapter: a binary package file
// is keyed by its repository-relative path, because the file is what carries
// the time (a version alone does not tell the architectures of a package
// apart). Indexes, by-hash files and source packages are not versioned
// releases here.
func (a *Adapter) ReleaseVersion(art registry.Artifact) (string, bool) {
	if art.Name == "" || !ValidPath(art.Path) || Classify(art.Path) != KindBinary {
		return "", false
	}
	return art.Path, true
}

// ReleaseTimes implements registry.ReleaseTimeAdapter, reading the
// Last-Modified header the repository sends for the package file. Debian's
// indexes state no time per package, but the pool file's modification time is
// when the repository received it, and archives keep it (Debian's and Ubuntu's
// do). The header is the repository's own, as for Maven's .pom: a mirror that
// copies files without their times makes everything look new, not old. A
// repository that sends no Last-Modified gives no time.
func (a *Adapter) ReleaseTimes(ctx context.Context, art registry.Artifact, cred *registry.Credential) (map[string]time.Time, error) {
	if !ValidPath(art.Path) {
		return nil, fmt.Errorf("apt: invalid repository path %q", art.Path)
	}
	target, err := a.requestURL(art.Path)
	if err != nil {
		return nil, err
	}
	resp, err := a.lastModified(ctx, target, cred)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return map[string]time.Time{}, nil
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return nil, fmt.Errorf("apt: %s: upstream status %d", art.Path, resp.StatusCode)
	}
	at, err := http.ParseTime(resp.Header.Get("Last-Modified"))
	if err != nil || at.IsZero() {
		return map[string]time.Time{}, nil
	}
	return map[string]time.Time{art.Path: at.UTC()}, nil
}

// lastModified asks for the headers of target without its body: a HEAD, or, for
// a server that does not answer HEAD, a GET of the first byte. The caller closes
// the body.
func (a *Adapter) lastModified(ctx context.Context, target string, cred *registry.Credential) (*http.Response, error) {
	do := func(method string, header map[string]string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, method, target, nil)
		if err != nil {
			return nil, err
		}
		if cred != nil {
			registry.ApplyCredential(req, *cred)
		}
		for k, v := range header {
			req.Header.Set(k, v)
		}
		return a.clientFor(cred).Do(req)
	}
	resp, err := do(http.MethodHead, nil)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusMethodNotAllowed && resp.StatusCode != http.StatusNotImplemented {
		return resp, nil
	}
	_ = resp.Body.Close()
	return do(http.MethodGet, map[string]string{"Range": "bytes=0-0"})
}
