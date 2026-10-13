package rpm

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

var _ registry.ReleaseTimeAdapter = (*Adapter)(nil)

// ReleaseVersion implements registry.ReleaseTimeAdapter: an rpm is keyed by its
// repository-relative path, which is how the repository's primary metadata
// names it (a version alone does not tell packages for several architectures
// apart). Delta rpms, source rpms' siblings and repodata/ files are not
// versioned releases here.
func (a *Adapter) ReleaseVersion(art registry.Artifact) (string, bool) {
	if art.Name == "" || !strings.HasSuffix(art.Path, ".rpm") || !ValidPath(art.Path) {
		return "", false
	}
	return art.Path, true
}

// ReleaseTimes implements registry.ReleaseTimeAdapter, reading from the
// repository's primary metadata the time of every package file it lists, keyed
// by path. The file time (the package file's modification time in the
// repository) is preferred to the build time, which the package's builder
// wrote; a package with only a build time gets that. The answer covers the
// whole repository, so only the requested path is returned.
//
// The file time is the repository's own: it is when the file was put there, as
// far as the repository's tooling keeps it, and a mirror that copies files
// without their times makes everything look new, not old.
func (a *Adapter) ReleaseTimes(ctx context.Context, art registry.Artifact, cred *registry.Credential) (map[string]time.Time, error) {
	all, err := a.primaryTimes(ctx, cred, art.Path)
	if err != nil {
		return nil, err
	}
	out := map[string]time.Time{}
	if at, ok := all[art.Path]; ok {
		out[art.Path] = at
	}
	return out, nil
}

// releaseMemo remembers the times a repository's primary metadata gave, by
// upstream and credential: the same read serves every package of the
// repository, so packages first seen in a burst share one.
//
// The primary metadata of a distribution is tens of megabytes, so the memo is
// kept longer than for the other ecosystems; a package it lacks is looked for
// again (see registry.IndexMemo.Get), so a package published meanwhile is found.
var releaseMemo = registry.NewIndexMemo[map[string]time.Time](10*time.Minute, 30*time.Second, 16)

// primaryTimes is the time of every package file of the repository, by path. A
// remembered answer that lacks path is read again.
func (a *Adapter) primaryTimes(ctx context.Context, cred *registry.Credential, path string) (map[string]time.Time, error) {
	has := func(m map[string]time.Time) bool { _, ok := m[path]; return ok }
	return releaseMemo.Get(registry.MemoKey(a.Upstream, "repodata/repomd.xml", cred), has, func() (map[string]time.Time, error) {
		repomd, err := a.FetchMetadata(ctx, registry.Artifact{Ecosystem: "rpm", Path: "repodata/repomd.xml"}, cred, "")
		if err != nil {
			return nil, err
		}
		if repomd.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("rpm: repomd.xml: upstream status %d", repomd.StatusCode)
		}
		primaryPath, err := PrimaryLocation(repomd.Body)
		if err != nil {
			return nil, err
		}
		raw, err := a.fetch(ctx, registry.Artifact{Ecosystem: "rpm", Path: primaryPath}, cred)
		if err != nil {
			return nil, err
		}
		defer func() { _ = raw.Close() }()
		plain, err := OpenMetadata(raw, primaryPath)
		if err != nil {
			return nil, err
		}
		defer func() { _ = plain.Close() }()

		times := map[string]time.Time{}
		err = ParsePrimary(plain, func(p PrimaryPackage) {
			at := p.FileTime
			if at <= 0 {
				at = p.BuildTime
			}
			if at > 0 && p.Location != "" {
				times[p.Location] = time.Unix(at, 0).UTC()
			}
		})
		if err != nil {
			return nil, err
		}
		return times, nil
	})
}
