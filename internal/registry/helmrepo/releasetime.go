package helmrepo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"sync"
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
	all, err := a.indexTimes(ctx, cred)
	if err != nil {
		return nil, err
	}
	out := map[string]time.Time{}
	for version, at := range all[art.Name] {
		out[version] = at
	}
	return out, nil
}

// releaseMemoTTL is how long the times read from a repository's index are
// reused. An index is large and the same read serves every chart of the
// repository, so versions first seen in a burst share one fetch.
const (
	releaseMemoTTL     = time.Minute
	releaseMemoEntries = 16
)

type releaseMemoEntry struct {
	times   map[string]map[string]time.Time
	expires time.Time
}

var (
	releaseMemoMu sync.Mutex
	releaseMemo   = map[string]releaseMemoEntry{}
)

// indexTimes is the created time of every chart version of the repository,
// keyed by chart name and version. The memo is keyed by upstream and by the
// credential used, so a private index is never answered to a caller without it.
func (a *Adapter) indexTimes(ctx context.Context, cred *registry.Credential) (map[string]map[string]time.Time, error) {
	key := a.Upstream + "\x00" + credentialKey(cred)
	releaseMemoMu.Lock()
	if e, ok := releaseMemo[key]; ok && time.Now().Before(e.expires) {
		releaseMemoMu.Unlock()
		return e.times, nil
	}
	releaseMemoMu.Unlock()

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

	releaseMemoMu.Lock()
	defer releaseMemoMu.Unlock()
	now := time.Now()
	if len(releaseMemo) >= releaseMemoEntries {
		for k, e := range releaseMemo {
			if !now.Before(e.expires) {
				delete(releaseMemo, k)
			}
		}
		for k := range releaseMemo {
			if len(releaseMemo) < releaseMemoEntries {
				break
			}
			delete(releaseMemo, k)
		}
	}
	releaseMemo[key] = releaseMemoEntry{times: times, expires: now.Add(releaseMemoTTL)}
	return times, nil
}

// credentialKey identifies a credential without keeping it.
func credentialKey(c *registry.Credential) string {
	if c == nil {
		return "anonymous"
	}
	sum := sha256.Sum256([]byte(c.Scheme + "\x00" + c.Token + "\x00" + c.Username + "\x00" + c.Password))
	return hex.EncodeToString(sum[:])
}
