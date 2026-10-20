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

// ReleaseTimeAuthority implements registry.ReleaseTimeAdapter: the index's
// created field is written by whoever runs the index tool.
func (a *Adapter) ReleaseTimeAuthority() registry.TimeAuthority { return registry.TimeByPublisher }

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
	view, err := a.indexView(ctx, cred, art.Name, art.Version)
	if err != nil {
		return nil, err
	}
	out := map[string]time.Time{}
	for version, at := range view.times[art.Name] {
		out[version] = at
	}
	return out, nil
}

// indexView is what the adapter keeps of a repository's index: when each chart
// version was created, and the upstream URL of its archive, by chart name and
// version.
type indexView struct {
	times map[string]map[string]time.Time
	urls  map[string]map[string]string
}

// releaseMemo remembers what an index gave, by upstream and credential: the
// same read serves every chart of the repository, so versions first seen in a
// burst share one fetch.
var releaseMemo = registry.NewIndexMemo[*indexView](time.Minute, 30*time.Second, 16)

// indexView reads the repository's index, or reuses what was read a moment
// ago. A remembered index that does not list name at version is read again (see
// registry.IndexMemo.Get).
func (a *Adapter) indexView(ctx context.Context, cred *registry.Credential, name, version string) (*indexView, error) {
	has := func(v *indexView) bool { _, ok := v.urls[name][version]; return ok }
	return releaseMemo.Get(registry.MemoKey(a.Upstream, IndexPath, cred), has, func() (*indexView, error) {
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
		view := &indexView{times: map[string]map[string]time.Time{}, urls: map[string]map[string]string{}}
		for _, n := range ix.Names() {
			for _, e := range ix.Entries(n) {
				if view.urls[n] == nil {
					view.urls[n] = map[string]string{}
				}
				view.urls[n][e.Version] = e.Source.URL
				if e.Created.IsZero() {
					continue
				}
				if view.times[n] == nil {
					view.times[n] = map[string]time.Time{}
				}
				view.times[n][e.Version] = e.Created
			}
		}
		return view, nil
	})
}
