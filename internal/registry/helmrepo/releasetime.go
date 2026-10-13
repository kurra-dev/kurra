package helmrepo

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

var _ registry.ReleaseTimeAdapter = (*Adapter)(nil)

// ReleaseVersion implements registry.ReleaseTimeAdapter: a chart archive and
// its provenance file are keyed by the chart's version. The index is not a
// package file.
func (a *Adapter) ReleaseVersion(art registry.Artifact) (string, bool) {
	if art.Version == "" || art.Name == "" {
		return "", false
	}
	if strings.HasSuffix(art.Path, ".tgz") || strings.HasSuffix(art.Path, ".tgz.prov") {
		return art.Version, true
	}
	return "", false
}

// ReleaseTimes implements registry.ReleaseTimeAdapter, reading the created
// field of each version of the chart in the repository's index. Versions with
// no created field, or one that is not a time, are absent.
//
// created is written by the repository's index tool when it adds a version
// and kept when the index is merged, so it states when the repository recorded
// the version; a repository that rebuilds its index from scratch gives every
// version the time of that rebuild, which makes old versions look new, not the
// reverse. It is not set by the registry as such: whoever runs the repository
// controls it.
func (a *Adapter) ReleaseTimes(ctx context.Context, art registry.Artifact, cred *registry.Credential) (map[string]time.Time, error) {
	all, err := a.indexTimes(ctx, cred, art.Name, art.Version)
	if err != nil {
		return nil, err
	}
	out := map[string]time.Time{}
	for version, at := range all[art.Name] {
		out[version] = at
	}
	return out, nil
}

// releaseMemo remembers what an index gave, by upstream and credential: the
// same read serves every chart of the repository, so versions first seen in a
// burst share one fetch.
var releaseMemo = registry.NewIndexMemo[map[string]map[string]time.Time](time.Minute, 30*time.Second, 16)

// indexTimes is the created time of every chart version of the repository,
// keyed by chart name and version. A remembered index that lacks name at
// version is read again (see registry.IndexMemo.Get).
func (a *Adapter) indexTimes(ctx context.Context, cred *registry.Credential, name, version string) (map[string]map[string]time.Time, error) {
	has := func(m map[string]map[string]time.Time) bool { _, ok := m[name][version]; return ok }
	return releaseMemo.Get(registry.MemoKey(a.Upstream, IndexPath, cred), has, func() (map[string]map[string]time.Time, error) {
		res, err := a.FetchMetadata(ctx, registry.Artifact{Ecosystem: "helm", Path: IndexPath}, cred, "")
		if err != nil {
			return nil, err
		}
		if res.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("helmrepo: index: upstream status %d", res.StatusCode)
		}
		ix, err := Parse(res.Body, a.Upstream)
		if err != nil {
			return nil, err
		}
		times := map[string]map[string]time.Time{}
		for _, name := range ix.Names() {
			for _, e := range ix.Entries(name) {
				if e.Created.IsZero() {
					continue
				}
				if times[name] == nil {
					times[name] = map[string]time.Time{}
				}
				times[name][e.Version] = e.Created
			}
		}
		return times, nil
	})
}
