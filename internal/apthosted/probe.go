package apthosted

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	aptregistry "github.com/kurra-dev/kurra/internal/registry/apt"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/storage"
)

const (
	// defaultProbeTimeout bounds the live checks of one mirror's upstream.
	defaultProbeTimeout = 15 * time.Second
	// maxProbeMirrors bounds how many of a tenant's mirrors one probe asks.
	maxProbeMirrors = 50
	// probeConcurrency is how many mirrors are asked at once.
	probeConcurrency = 4
	// maxMemoryDocs bounds how many metadata documents of a mirror are read
	// from the gateway's memory.
	maxMemoryDocs = 64
	// maxStoredIndexes bounds how many by-hash files of a mirror are searched,
	// the most recently cached first, and maxStoredBytes how large one may be.
	maxStoredIndexes       = 8
	maxStoredBytes   int64 = 128 << 20
	// listPageSize and maxListPages bound the listing of a mirror's cached
	// files that looks for by-hash files.
	listPageSize = 1000
	maxListPages = 10
)

// hashedKey matches the last part of a cache key whose repository path was too
// long to keep and was replaced by its hash. By-hash files named by a SHA512
// digest are such paths.
var hashedKey = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Prober implements reservations.Prober for apt. A repository has no
// per-package endpoint, so it looks the name up in the Packages indexes the
// mirror holds: the ones the gateway cached in memory when a client fetched
// them and the by-hash index files cached in the tenant's bucket (apt fetches
// the index of a suite that way when the suite offers it). A name is found
// when a stanza's Package field is exactly the name; Provides do not count.
//
// Before the indexes of a suite count as the upstream's answer, the suite's
// InRelease (or Release) is fetched live with the mirror's credential, the
// shared upstream client and the per-upstream rate limit and backoff. When the
// upstream cannot answer, the same indexes still decide, as the mirror's own
// record of what it served. A suite the upstream no longer has is ignored.
//
// A mirror whose suites no client has fetched has no index to search, so a
// name that only it serves is not found. The by-hash files are found by
// listing the mirror's cached files, which is bounded: a mirror that cached a
// very large number of files may hold by-hash files that are not searched.
type Prober struct {
	Registries registries.Store
	Gateway    *cache.Gateway
	// Client is the SSRF-guarded upstream client the mirrors use.
	Client *http.Client
	// Timeout bounds the live checks of one mirror; zero means
	// defaultProbeTimeout.
	Timeout time.Duration
}

var _ reservations.Prober = (*Prober)(nil)

// Probe implements reservations.Prober.
func (p *Prober) Probe(ctx context.Context, organizationID, tenantID string, _ ecosystem.Ecosystem, name string) (reservations.ProbeResult, error) {
	mirrors, err := p.mirrors(ctx, tenantID)
	if err != nil {
		return reservations.ProbeResult{}, err
	}
	principal := auth.Principal{TenantID: tenantID, OrganizationID: organizationID}

	answers := make([]mirrorAnswer, len(mirrors))
	sem := make(chan struct{}, probeConcurrency)
	var wg sync.WaitGroup
	for i, m := range mirrors {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			answers[i] = p.probeMirror(ctx, principal, m, name)
		}()
	}
	wg.Wait()

	var res reservations.ProbeResult
	allFromCache := true
	for i, a := range answers {
		ref := reservations.MirrorRef{ID: mirrors[i].ID, Slug: mirrors[i].Slug}
		if a.found {
			res.Found = append(res.Found, ref)
			if !a.fromCache {
				allFromCache = false
			}
		}
		if a.failed {
			res.Failed = append(res.Failed, ref)
		}
	}
	switch {
	case len(res.Found) > 0:
		res.Outcome = reservations.ProbePublic
		res.FromCache = allFromCache
	case len(res.Failed) > 0:
		res.Outcome = reservations.ProbeUnavailable
	default:
		res.Outcome = reservations.ProbeNotPublic
	}
	return res, nil
}

// mirrors lists the tenant's active apt mirrors that have an upstream.
func (p *Prober) mirrors(ctx context.Context, tenantID string) ([]registries.Registry, error) {
	var out []registries.Registry
	cursor := ""
	for {
		page, err := p.Registries.List(ctx, tenantID, registries.ListFilter{
			Ecosystem: registries.Apt, Kind: registries.KindMirror, State: registries.StateActive, Cursor: cursor,
		})
		if err != nil {
			return nil, err
		}
		for _, m := range page.Records {
			if strings.TrimSpace(m.UpstreamURL) != "" && len(out) < maxProbeMirrors {
				out = append(out, m)
			}
		}
		if !page.HasMore || len(out) >= maxProbeMirrors {
			return out, nil
		}
		cursor = page.NextCursor
	}
}

// mirrorAnswer is what one mirror knows about a name.
type mirrorAnswer struct {
	found bool
	// fromCache is true when the name was found only in indexes of a suite
	// whose upstream could not be asked.
	fromCache bool
	// failed is true when the upstream of a suite the mirror holds files of
	// could not be asked.
	failed bool
}

// suiteState is what the live check of a suite's Release file found.
type suiteState int

const (
	suiteLive suiteState = iota
	suiteGone
	suiteUnreachable
)

// index is a Packages index a mirror holds: its path in the repository ("" when
// the cache key kept only a hash of it) and either its bytes (held in memory)
// or the storage key of its by-hash file.
type index struct {
	path string
	body []byte
	key  string
}

// keyPrefix is the cache key prefix of the mirror's files, which is also
// their storage key without the registry's prefix.
func keyPrefix(m registries.Registry) string {
	return strings.TrimSuffix(aptregistry.MirrorArtifact(m, "", "", "x").CacheKey(), "x")
}

func (p *Prober) probeMirror(ctx context.Context, principal auth.Principal, m registries.Registry, name string) mirrorAnswer {
	indexes, dirs := p.indexes(ctx, principal, m)
	if len(indexes) == 0 {
		return mirrorAnswer{}
	}
	timeout := p.Timeout
	if timeout <= 0 {
		timeout = defaultProbeTimeout
	}
	liveCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var ans mirrorAnswer
	state := map[string]suiteState{}
	anyLive, anyUnreachable := false, false
	adapter := aptregistry.NewForUpstream(m.UpstreamURL, p.Client)
	for _, dir := range dirs {
		st := p.suiteState(liveCtx, principal, m, adapter, dir)
		state[dir] = st
		anyLive = anyLive || st == suiteLive
		anyUnreachable = anyUnreachable || st == suiteUnreachable
	}
	ans.failed = anyUnreachable

	// An index whose suite is not known takes the state of the mirror's
	// suites as a whole: the upstream answered for some, none answered, or
	// there is nothing to ask.
	unknownSuite := suiteUnreachable
	switch {
	case anyLive:
		unknownSuite = suiteLive
	case len(dirs) > 0 && !anyUnreachable:
		unknownSuite = suiteGone
	}

	for _, ix := range indexes {
		st := unknownSuite
		if ix.path != "" {
			st = state[aptregistry.ReleaseDir(ix.path)]
		}
		if st == suiteGone {
			continue
		}
		has, err := p.indexHas(ctx, principal.TenantID, ix, name)
		if err != nil {
			slog.WarnContext(ctx, "apt name probe: index unreadable", "registry_id", m.ID, "path", ix.path, "err", err)
			continue
		}
		if !has {
			continue
		}
		ans.found = true
		if st == suiteLive {
			ans.fromCache = false
			return ans
		}
		ans.fromCache = true
	}
	return ans
}

// suiteState fetches the Release file of a suite live, trying InRelease and
// then Release.
func (p *Prober) suiteState(ctx context.Context, principal auth.Principal, m registries.Registry, adapter *aptregistry.Adapter, dir string) suiteState {
	for _, file := range []string{"InRelease", "Release"} {
		rel := file
		if dir != "" {
			rel = dir + "/" + file
		}
		res, err := p.Gateway.FetchMetadataLiveThrottled(ctx, principal, aptregistry.MirrorArtifact(m, "", "", rel), adapter)
		switch {
		case err != nil:
			slog.WarnContext(ctx, "apt name probe: upstream could not be asked", "registry_id", m.ID, "path", rel, "err", err)
			return suiteUnreachable
		case res.Stale:
			return suiteUnreachable
		case res.StatusCode == http.StatusOK:
			return suiteLive
		case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
			continue
		default:
			return suiteUnreachable
		}
	}
	return suiteGone
}

// indexes lists the Packages indexes the mirror holds, the ones in memory
// first, and the directories whose Release files describe the suites the
// mirror holds files of.
func (p *Prober) indexes(ctx context.Context, principal auth.Principal, m registries.Registry) ([]index, []string) {
	prefix := keyPrefix(m)
	var out []index
	dirSet := map[string]bool{}
	for _, doc := range p.Gateway.CachedMetadataUnder(principal, prefix, maxMemoryDocs) {
		if !aptregistry.ValidPath(doc.Path) {
			continue
		}
		isIndex := aptregistry.IsPackagesIndex(doc.Path)
		if isIndex {
			out = append(out, index{path: doc.Path, body: doc.Body})
		}
		if isIndex || aptregistry.IsTrustRoot(doc.Path) {
			dirSet[aptregistry.ReleaseDir(doc.Path)] = true
		}
	}

	for _, ix := range p.storedIndexes(ctx, principal.TenantID, m, prefix) {
		out = append(out, ix)
		if ix.path != "" {
			dirSet[aptregistry.ReleaseDir(ix.path)] = true
		}
	}
	dirs := make([]string, 0, len(dirSet))
	for d := range dirSet {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	return out, dirs
}

// storedIndexes lists the by-hash files in the mirror's part of the tenant's
// bucket that may be Packages indexes, the most recently cached first.
func (p *Prober) storedIndexes(ctx context.Context, tenantID string, m registries.Registry, prefix string) []index {
	store, err := p.Gateway.TenantStorage(ctx, tenantID)
	if err != nil {
		slog.WarnContext(ctx, "apt name probe: tenant storage unavailable", "registry_id", m.ID, "err", err)
		return nil
	}
	lister, ok := store.(storage.PrefixStore)
	if !ok {
		return nil
	}
	storagePrefix := registries.MirrorPrefix(m) + prefix
	var found []storage.ListedObject
	cursor := ""
	for page := 0; page < maxListPages; page++ {
		listed, err := lister.ListPrefix(ctx, storagePrefix, cursor, listPageSize)
		if err != nil {
			slog.WarnContext(ctx, "apt name probe: cache listing failed", "registry_id", m.ID, "err", err)
			break
		}
		for _, o := range listed.Objects {
			rel := strings.TrimPrefix(o.Key, storagePrefix)
			if o.Size <= maxStoredBytes && (aptregistry.IsPackagesByHash(rel) || hashedKey.MatchString(rel)) {
				found = append(found, o)
			}
		}
		if listed.NextCursor == "" {
			break
		}
		cursor = listed.NextCursor
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].LastModified.After(found[j].LastModified) })
	if len(found) > maxStoredIndexes {
		found = found[:maxStoredIndexes]
	}
	out := make([]index, 0, len(found))
	for _, o := range found {
		rel := strings.TrimPrefix(o.Key, storagePrefix)
		if hashedKey.MatchString(rel) {
			rel = ""
		}
		out = append(out, index{path: rel, key: o.Key})
	}
	return out
}

// indexHas reports whether the index has a package called name.
func (p *Prober) indexHas(ctx context.Context, tenantID string, ix index, name string) (bool, error) {
	if ix.body != nil {
		return searchIndex(bytes.NewReader(ix.body), name)
	}
	store, err := p.Gateway.TenantStorage(ctx, tenantID)
	if err != nil {
		return false, err
	}
	rc, err := store.Get(ctx, ix.key)
	if errors.Is(err, storage.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { _ = rc.Close() }()
	return searchIndex(rc, name)
}

// searchIndex decompresses an index and looks the name up in it.
func searchIndex(r io.Reader, name string) (bool, error) {
	plain, err := aptregistry.OpenIndex(r)
	if err != nil {
		return false, err
	}
	return aptregistry.HasPackage(plain, name)
}
