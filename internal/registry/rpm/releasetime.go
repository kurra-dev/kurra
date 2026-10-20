package rpm

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

var _ registry.ReleaseTimeAdapter = (*Adapter)(nil)

// ReleaseTimeAuthority implements registry.ReleaseTimeAdapter: the time is the
// repository's metadata file time. The build-time fallback is the builder's
// own statement, which this classification does not cover.
func (a *Adapter) ReleaseTimeAuthority() registry.TimeAuthority { return registry.TimeByRepository }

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
	recs, err := a.primaryRecords(ctx, cred, art.Path)
	if err != nil {
		return nil, err
	}
	out := map[string]time.Time{}
	if r, ok := recs.packages[art.Path]; ok && r.at > 0 {
		out[art.Path] = time.Unix(r.at, 0).UTC()
	}
	return out, nil
}

// primaryRecord is what the adapter keeps of one package in the primary
// metadata: when the repository put the file there (Unix seconds, 0 if it does
// not say) and the checksum it lists for it.
type primaryRecord struct {
	at  int64
	sum checksum
}

// primaryIndex is a repository's primary metadata: its packages by path, and
// whether the file hashed to the checksum repomd.xml lists for it (true also
// when repomd.xml lists none the cache holds a file to).
type primaryIndex struct {
	packages    map[string]primaryRecord
	matchesList bool
	// listsChecksum is whether repomd.xml states a checksum for the primary
	// file at all, so matchesList is a comparison and not a lack of one.
	listsChecksum bool
	// repomd is the repomd.xml read, and sig its detached signature, read the
	// first time a package is verified: only that check needs it.
	repomd []byte
	sig    *repomdSig
}

// primaryMemo remembers a repository's primary metadata, by upstream and
// credential: the same read serves every package of the repository, so
// packages first seen in a burst share one. The age check and the digest lookup
// both read it.
//
// The primary metadata of a distribution is tens of megabytes, so the memo is
// kept longer than for the other ecosystems; a package it lacks is looked for
// again (see registry.IndexMemo.Get), so a package published meanwhile is found.
var primaryMemo = registry.NewIndexMemo[primaryIndex](10*time.Minute, 30*time.Second, 16)

// primaryRecords is the record of every package file of the repository, by
// path. A remembered answer that lacks path is read again.
func (a *Adapter) primaryRecords(ctx context.Context, cred *registry.Credential, path string) (primaryIndex, error) {
	has := func(m primaryIndex) bool { _, ok := m.packages[path]; return ok }
	return primaryMemo.Get(registry.MemoKey(a.Upstream, "repodata/repomd.xml", cred), has, func() (primaryIndex, error) {
		repomd, err := a.FetchMetadata(ctx, registry.Artifact{Ecosystem: "rpm", Path: "repodata/repomd.xml"}, cred, "")
		if err != nil {
			return primaryIndex{}, err
		}
		if repomd.StatusCode != http.StatusOK {
			return primaryIndex{}, fmt.Errorf("rpm: repomd.xml: upstream status %d", repomd.StatusCode)
		}
		primaryPath, listed, err := primaryFile(repomd.Body)
		if err != nil {
			return primaryIndex{}, err
		}
		raw, err := a.fetch(ctx, registry.Artifact{Ecosystem: "rpm", Path: primaryPath}, cred)
		if err != nil {
			return primaryIndex{}, err
		}
		defer func() { _ = raw.Close() }()

		// The file is hashed as stored, as repomd.xml lists it, while it is read.
		h256, h512 := sha256.New(), sha512.New()
		stored := io.TeeReader(raw, io.MultiWriter(h256, h512))
		plain, err := OpenMetadata(stored, primaryPath)
		if err != nil {
			return primaryIndex{}, err
		}
		defer func() { _ = plain.Close() }()

		idx := primaryIndex{packages: map[string]primaryRecord{}, repomd: repomd.Body, listsChecksum: listed.alg != 0, sig: &repomdSig{}}
		err = ParsePrimary(plain, func(p PrimaryPackage) {
			at := p.FileTime
			if at <= 0 {
				at = p.BuildTime
			}
			if p.Location != "" && (at > 0 || p.Checksum.alg != 0) {
				idx.packages[p.Location] = primaryRecord{at: max(at, 0), sum: p.Checksum}
			}
		})
		if err != nil {
			return primaryIndex{}, err
		}
		if _, err := io.Copy(io.Discard, stored); err != nil { // whatever follows the document
			return primaryIndex{}, err
		}
		idx.matchesList = listed.matches(h256.Sum(nil), h512.Sum(nil))
		return idx, nil
	})
}
