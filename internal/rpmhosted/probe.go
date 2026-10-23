package rpmhosted

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	rpmregistry "github.com/kurra-dev/kurra/internal/registry/rpm"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/storage"
)

const (
	// defaultProbeTimeout bounds one probe of an upstream, which reads the
	// repository's package listing; a listing that is cached already is read
	// from the tenant's bucket.
	defaultProbeTimeout = 30 * time.Second
	// maxProbeMirrors bounds how many of a tenant's mirrors one probe asks.
	maxProbeMirrors = 50
	// probeConcurrency is how many upstreams are asked at once.
	probeConcurrency = 4
	// maxCachedListings bounds how many cached package listings of one mirror
	// are read when its upstream cannot be asked.
	maxCachedListings = 3
)

// Prober implements reservations.Prober for RPM. A repository has no
// per-package endpoint, so it looks the name up in each RPM mirror's package
// listing (the primary file repomd.xml names): the repository's repomd.xml is
// fetched live, the listing it names is read through the mirror's cache (it is
// cached under the mirror's prefix, verified against its checksum, after the
// first read) and every package's own name is compared with the name asked
// for. Requests use the mirror's credential, the shared upstream client and
// the per-upstream rate limit and backoff. Mirrors that share an upstream and
// a credential are asked once.
//
// An upstream that cannot answer (an error, a timeout, a throttling window, a
// repository without a usable listing) is "unreachable", and then the package
// listings the mirror cached earlier decide.
type Prober struct {
	Registries registries.Store
	Gateway    *cache.Gateway
	// Client is the SSRF-guarded upstream client the mirrors use.
	Client *http.Client
	// Timeout bounds one upstream probe; zero means defaultProbeTimeout.
	Timeout time.Duration
}

var _ reservations.Prober = (*Prober)(nil)

// probeGroup is the mirrors that share one upstream and credential.
type probeGroup struct {
	mirrors []registries.Registry
}

func (g probeGroup) refs() []reservations.MirrorRef {
	refs := make([]reservations.MirrorRef, len(g.mirrors))
	for i, m := range g.mirrors {
		refs[i] = reservations.MirrorRef{ID: m.ID, Slug: m.Slug}
	}
	return refs
}

// mirrorGroups lists the tenant's active RPM mirrors and groups them by
// upstream URL and credential.
func (p *Prober) mirrorGroups(ctx context.Context, tenantID string) ([]probeGroup, error) {
	var groups []probeGroup
	index := map[string]int{}
	total := 0
	cursor := ""
	for {
		page, err := p.Registries.List(ctx, tenantID, registries.ListFilter{
			Ecosystem: registries.RPM, Kind: registries.KindMirror, State: registries.StateActive, Cursor: cursor,
		})
		if err != nil {
			return nil, err
		}
		for _, m := range page.Records {
			upstream := strings.TrimRight(m.UpstreamURL, "/")
			if upstream == "" || total >= maxProbeMirrors {
				continue
			}
			total++
			key := upstream + "\n" + m.UpstreamCredentialID
			if i, ok := index[key]; ok {
				groups[i].mirrors = append(groups[i].mirrors, m)
				continue
			}
			index[key] = len(groups)
			groups = append(groups, probeGroup{mirrors: []registries.Registry{m}})
		}
		if !page.HasMore || total >= maxProbeMirrors {
			return groups, nil
		}
		cursor = page.NextCursor
	}
}

// Probe implements reservations.Prober.
func (p *Prober) Probe(ctx context.Context, organizationID, tenantID string, _ ecosystem.Ecosystem, name string) (reservations.ProbeResult, error) {
	groups, err := p.mirrorGroups(ctx, tenantID)
	if err != nil {
		return reservations.ProbeResult{}, err
	}
	principal := auth.Principal{TenantID: tenantID, OrganizationID: organizationID}

	type answer struct {
		found, failed []reservations.MirrorRef
		fromCache     bool
	}
	answers := make([]answer, len(groups))
	sem := make(chan struct{}, probeConcurrency)
	var wg sync.WaitGroup
	for i, g := range groups {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			answers[i].found, answers[i].failed, answers[i].fromCache = p.probeGroup(ctx, principal, g, name)
		}()
	}
	wg.Wait()

	var res reservations.ProbeResult
	allFromCache := true
	for _, a := range answers {
		res.Found = append(res.Found, a.found...)
		res.Failed = append(res.Failed, a.failed...)
		if len(a.found) > 0 && !a.fromCache {
			allFromCache = false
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

// probeGroup asks one upstream, through the group's first mirror, and falls
// back to the cached package listings of every mirror of the group when it
// cannot answer.
func (p *Prober) probeGroup(ctx context.Context, principal auth.Principal, g probeGroup, name string) (found, failed []reservations.MirrorRef, fromCache bool) {
	lead := g.mirrors[0]
	timeout := p.Timeout
	if timeout <= 0 {
		timeout = defaultProbeTimeout
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	has, err := p.upstreamHas(probeCtx, principal, lead, name)
	if err == nil {
		if has {
			return g.refs(), nil, false
		}
		return nil, nil, false
	}
	slog.WarnContext(ctx, "rpm name probe: upstream could not be asked", "registry_id", lead.ID, "name", name, "err", err)

	failed = g.refs()
	for _, m := range g.mirrors {
		if p.cachedListingHas(ctx, principal.TenantID, m, name) {
			found = append(found, reservations.MirrorRef{ID: m.ID, Slug: m.Slug})
		}
	}
	return found, failed, len(found) > 0
}

// upstreamHas reads the mirror's current package listing and reports whether
// a package is named name.
func (p *Prober) upstreamHas(ctx context.Context, principal auth.Principal, m registries.Registry, name string) (bool, error) {
	adapter := rpmregistry.NewForUpstream(m.UpstreamURL, p.Client)
	res, err := p.Gateway.FetchMetadataLiveThrottled(ctx, principal, rpmregistry.MirrorArtifact(m, "", "", "repodata/repomd.xml"), adapter)
	if err != nil {
		return false, err
	}
	if res.StatusCode != http.StatusOK {
		return false, fmt.Errorf("repomd.xml answered %d", res.StatusCode)
	}
	primaryPath, err := rpmregistry.PrimaryLocation(res.Body)
	if err != nil {
		return false, err
	}

	art := rpmregistry.MirrorArtifact(m, "", "", primaryPath)
	var raw io.ReadCloser
	if sum, ok := rpmregistry.ChecksumName(primaryPath); ok {
		art.ExpectedSHA256 = sum
		raw, _, err = p.Gateway.FetchWithAdapterAndMode(ctx, principal, art, adapter)
		if err != nil {
			return false, err
		}
	} else {
		live, err := p.Gateway.FetchMetadataLiveThrottled(ctx, principal, art, adapter)
		if err != nil {
			return false, err
		}
		if live.StatusCode != http.StatusOK {
			return false, fmt.Errorf("package listing answered %d", live.StatusCode)
		}
		raw = io.NopCloser(bytes.NewReader(live.Body))
	}
	defer func() { _ = raw.Close() }()
	return listingHas(raw, primaryPath, name)
}

// listingHas reports whether the package listing in r, the file called path,
// has a package named name.
func listingHas(r io.Reader, path, name string) (bool, error) {
	plain, err := rpmregistry.OpenMetadata(r, path)
	if err != nil {
		return false, err
	}
	defer func() { _ = plain.Close() }()
	found := false
	err = rpmregistry.ParsePrimary(plain, func(p rpmregistry.PrimaryPackage) {
		if p.Name == name {
			found = true
		}
	})
	return found, err
}

// cachedListingHas reports whether a package listing the mirror cached
// earlier has a package named name. Listings are cached under the mirror's own
// prefix once their bytes matched their checksum.
func (p *Prober) cachedListingHas(ctx context.Context, tenantID string, m registries.Registry, name string) bool {
	store, err := p.Gateway.TenantStorage(ctx, tenantID)
	if err != nil {
		slog.WarnContext(ctx, "rpm name probe: tenant storage unavailable", "registry_id", m.ID, "err", err)
		return false
	}
	lister, ok := store.(storage.PrefixStore)
	if !ok {
		return false
	}
	probeKey := rpmregistry.MirrorArtifact(m, "", "", "repodata/x").StorageKey
	prefix := strings.TrimSuffix(probeKey, "x")

	var listings []string
	cursor := ""
	for len(listings) < maxCachedListings {
		page, err := lister.ListPrefix(ctx, prefix, cursor, 0)
		if err != nil {
			slog.WarnContext(ctx, "rpm name probe: cache lookup failed", "registry_id", m.ID, "err", err)
			return false
		}
		for _, o := range page.Objects {
			if isPrimaryListing(o.Key) && len(listings) < maxCachedListings {
				listings = append(listings, o.Key)
			}
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	for _, key := range listings {
		rc, err := store.Get(ctx, key)
		if errors.Is(err, storage.ErrNotFound) {
			continue
		}
		if err != nil {
			slog.WarnContext(ctx, "rpm name probe: cached listing unreadable", "registry_id", m.ID, "err", err)
			continue
		}
		has, err := listingHas(rc, key, name)
		_ = rc.Close()
		if err != nil {
			slog.WarnContext(ctx, "rpm name probe: cached listing unreadable", "registry_id", m.ID, "err", err)
			continue
		}
		if has {
			return true
		}
	}
	return false
}

// isPrimaryListing reports whether key is the object of a cached primary
// file, in any of the compressions repositories use.
func isPrimaryListing(key string) bool {
	file := key[strings.LastIndex(key, "/")+1:]
	for _, suffix := range []string{"-primary.xml", "-primary.xml.gz", "-primary.xml.zst", "-primary.xml.xz", "-primary.xml.bz2"} {
		if strings.HasSuffix(file, suffix) {
			return true
		}
	}
	return false
}
