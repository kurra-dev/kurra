package apk

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/apkfile"
	"github.com/kurra-dev/kurra/internal/registry"
)

var _ registry.ReleaseTimeAdapter = (*Adapter)(nil)

// ReleaseTimeAuthority implements registry.ReleaseTimeAdapter: the APKINDEX
// build time is written by the builder.
func (a *Adapter) ReleaseTimeAuthority() registry.TimeAuthority { return registry.TimeByPublisher }

// ReleaseVersion implements registry.ReleaseTimeAdapter: a .apk file is keyed
// by its package's version, revision included. The index is not a package file.
func (a *Adapter) ReleaseVersion(art registry.Artifact) (string, bool) {
	if art.Name == "" || art.Version == "" || !strings.HasSuffix(art.Path, ".apk") {
		return "", false
	}
	return art.Version, true
}

// ReleaseTimes implements registry.ReleaseTimeAdapter, reading the build time
// (t:) the repository's APKINDEX records for each version of the package. A
// package with no build time is absent.
//
// The build time is written by the builder that made the package, which for
// Alpine's own repositories is the distribution's build infrastructure; the
// index states no later time of its own, so a package built long before it was
// published looks as old as its build. Whoever builds a third-party repository
// controls the field.
func (a *Adapter) ReleaseTimes(ctx context.Context, art registry.Artifact, cred *registry.Credential) (map[string]time.Time, error) {
	indexPath := art.Path[:strings.LastIndex(art.Path, "/")+1] + IndexFile
	all, err := a.indexTimes(ctx, indexPath, cred, art.Name, art.Version)
	if err != nil {
		return nil, err
	}
	out := map[string]time.Time{}
	for version, at := range all[art.Name] {
		out[version] = at
	}
	return out, nil
}

// releaseMemo remembers what an index gave, by upstream, index and credential.
var releaseMemo = registry.NewIndexMemo[map[string]map[string]time.Time](2*time.Minute, 30*time.Second, 16)

// indexTimes is the build time of every package version of one index, by name
// and version. A remembered index that lacks name at version is read again (see
// registry.IndexMemo.Get).
func (a *Adapter) indexTimes(ctx context.Context, indexPath string, cred *registry.Credential, name, version string) (map[string]map[string]time.Time, error) {
	has := func(m map[string]map[string]time.Time) bool { _, ok := m[name][version]; return ok }
	return releaseMemo.Get(registry.MemoKey(a.Upstream, indexPath, cred), has, func() (map[string]map[string]time.Time, error) {
		res, err := a.FetchMetadata(ctx, registry.Artifact{Ecosystem: "apk", Path: indexPath}, cred, "")
		if err != nil {
			return nil, err
		}
		if res.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("apk: %s: upstream status %d", indexPath, res.StatusCode)
		}
		times, err := buildTimes(res.Body)
		if err != nil {
			return nil, fmt.Errorf("apk: %s: %w", indexPath, err)
		}
		return times, nil
	})
}

// maxIndexText bounds the APKINDEX text read from a compressed index.
const maxIndexText int64 = apkfile.MaxIndexTextBytes

// buildTimes reads the P: (name), V: (version) and t: (build time) of every
// stanza of an APKINDEX.tar.gz. It reads only those fields and does not
// validate the rest, because it serves a repository that is not ours: the
// strict reader of apkfile refuses entries the real Alpine index contains.
// The signature segment is skipped; it is verified by the client.
func buildTimes(index []byte) (map[string]map[string]time.Time, error) {
	zr, err := gzip.NewReader(bytes.NewReader(index))
	if err != nil {
		return nil, fmt.Errorf("not a gzip file: %w", err)
	}
	defer func() { _ = zr.Close() }()
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, errors.New("the archive has no APKINDEX")
		}
		if err != nil {
			return nil, fmt.Errorf("not a tar archive: %w", err)
		}
		if h.Name != "APKINDEX" {
			continue
		}
		return scanIndex(registry.NewBoundedReader(tr, maxIndexText))
	}
}

func scanIndex(r io.Reader) (map[string]map[string]time.Time, error) {
	times := map[string]map[string]time.Time{}
	var name, version string
	var built int64
	flush := func() {
		if name != "" && version != "" && built > 0 {
			if times[name] == nil {
				times[name] = map[string]time.Time{}
			}
			times[name][version] = time.Unix(built, 0).UTC()
		}
		name, version, built = "", "", 0
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			flush()
			continue
		}
		if len(line) < 2 || line[1] != ':' {
			continue
		}
		switch line[0] {
		case 'P':
			name = line[2:]
		case 'V':
			version = line[2:]
		case 't':
			built, _ = strconv.ParseInt(line[2:], 10, 64)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	flush()
	return times, nil
}
