package maven

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

// releaseSidecars are the checksum and signature suffixes of a published
// file; they are served with the file they describe and not gated apart.
var releaseSidecars = []string{".sha1", ".md5", ".sha256", ".sha512", ".asc"}

// snapshotStamp matches the timestamp and build number of a deployed
// snapshot file name (1.0-20260101.120000-1.jar).
var snapshotStamp = regexp.MustCompile(`-\d{8}\.\d{6}-\d+`)

// ReleaseVersion implements registry.ReleaseTimeAdapter: every file of a
// version directory (jar, pom, module, sources, javadoc, classifier jars)
// is keyed by that version. maven-metadata.xml, `.meta/` files and checksum
// or signature sidecars are not released files, and SNAPSHOT versions are
// not covered: they are mutable and have no stable publish time.
func (a *Adapter) ReleaseVersion(art registry.Artifact) (string, bool) {
	if art.Version == "" || strings.HasPrefix(art.Path, ".meta/") {
		return "", false
	}
	file := art.Path
	if i := strings.LastIndex(file, "/"); i >= 0 {
		file = file[i+1:]
	}
	if file == "maven-metadata.xml" || strings.HasPrefix(file, "maven-metadata.xml.") {
		return "", false
	}
	for _, suffix := range releaseSidecars {
		if strings.HasSuffix(file, suffix) {
			return "", false
		}
	}
	if strings.HasSuffix(art.Version, "-SNAPSHOT") || snapshotStamp.MatchString(file) {
		return "", false
	}
	return art.Version, true
}

// ReleaseTimes implements registry.ReleaseTimeAdapter. Maven metadata has no
// publish times, so the time is the Last-Modified of the version's .pom on
// the upstream (the deploy time on Maven Central), read with a HEAD. Only
// art.Version is returned; an absent or unreadable Last-Modified gives an
// empty map.
func (a *Adapter) ReleaseTimes(ctx context.Context, art registry.Artifact, cred *registry.Credential) (map[string]time.Time, error) {
	pom, err := pomPath(art.Name, art.Version)
	if err != nil {
		return nil, err
	}
	resp, err := a.probe(ctx, http.MethodHead, pom, cred)
	if err == nil && (resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotImplemented) {
		_ = resp.Body.Close()
		resp, err = a.probe(ctx, http.MethodGet, pom, cred)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, registry.NewErrUpstreamStatus(art, resp)
	}
	at, err := http.ParseTime(resp.Header.Get("Last-Modified"))
	if err != nil || at.IsZero() {
		return map[string]time.Time{}, nil
	}
	return map[string]time.Time{art.Version: at}, nil
}

// probe sends one request for path; the body of a GET is never read.
func (a *Adapter) probe(ctx context.Context, method, path string, cred *registry.Credential) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, a.upstreamURL(path), nil)
	if err != nil {
		return nil, err
	}
	if cred != nil {
		registry.ApplyCredential(req, *cred)
	}
	return a.clientFor(cred).Do(req)
}

// pomPath is the repository path of a version's .pom for name
// (groupId:artifactId).
func pomPath(name, version string) (string, error) {
	group, artifactID, ok := strings.Cut(name, ":")
	if !ok || group == "" || artifactID == "" || version == "" {
		return "", fmt.Errorf("maven: release time needs groupId:artifactId and a version, got %q %q", name, version)
	}
	for _, part := range []string{group, artifactID, version} {
		if strings.ContainsAny(part, `/\`) || strings.Contains(part, "..") {
			return "", fmt.Errorf("maven: invalid coordinate %q", part)
		}
	}
	return strings.ReplaceAll(group, ".", "/") + "/" + artifactID + "/" + version + "/" + artifactID + "-" + version + ".pom", nil
}

var _ registry.ReleaseTimeAdapter = (*Adapter)(nil)

// ReleaseTimeAuthority implements registry.ReleaseTimeAdapter: the time is the
// repository's file modification time.
func (a *Adapter) ReleaseTimeAuthority() registry.TimeAuthority { return registry.TimeByRepository }
