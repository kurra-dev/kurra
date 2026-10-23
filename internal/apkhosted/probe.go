package apkhosted

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/internal/apkfile"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	apkregistry "github.com/kurra-dev/kurra/internal/registry/apk"
	"github.com/kurra-dev/kurra/internal/reservations"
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
)

// Prober implements reservations.Prober for apk. A repository has no
// per-package endpoint, so it looks the name up in the APKINDEX files the
// mirror holds: the ones the gateway cached in memory when a client fetched
// them. Each of those is fetched again live with the mirror's credential, the
// shared upstream client and the per-upstream rate limit and backoff, and the
// live index decides; when the upstream cannot answer, the cached copy still
// does, as the mirror's own record of what it served. An index the upstream no
// longer has is ignored. A name is found when a stanza's P field is exactly the
// name; provides do not count.
//
// A mirror whose indexes no client has fetched has nothing to search, so a
// name that only it serves is not found.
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

// mirrors lists the tenant's active apk mirrors that have an upstream.
func (p *Prober) mirrors(ctx context.Context, tenantID string) ([]registries.Registry, error) {
	var out []registries.Registry
	cursor := ""
	for {
		page, err := p.Registries.List(ctx, tenantID, registries.ListFilter{
			Ecosystem: registries.Apk, Kind: registries.KindMirror, State: registries.StateActive, Cursor: cursor,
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
	// fromCache is true when the name was found only in indexes whose
	// upstream could not be asked.
	fromCache bool
	// failed is true when the upstream of an index the mirror holds could not
	// be asked.
	failed bool
}

// keyPrefix is the cache key prefix of the mirror's files.
func keyPrefix(m registries.Registry) string {
	return strings.TrimSuffix(apkregistry.MirrorArtifact(m, "", "", "x").CacheKey(), "x")
}

func (p *Prober) probeMirror(ctx context.Context, principal auth.Principal, m registries.Registry, name string) mirrorAnswer {
	var ans mirrorAnswer
	var cached []cache.CachedMetadataDoc
	for _, doc := range p.Gateway.CachedMetadataUnder(principal, keyPrefix(m), maxMemoryDocs) {
		if apkregistry.Classify(doc.Path) == apkregistry.KindIndex {
			cached = append(cached, doc)
		}
	}
	if len(cached) == 0 {
		return ans
	}
	timeout := p.Timeout
	if timeout <= 0 {
		timeout = defaultProbeTimeout
	}
	liveCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	adapter := apkregistry.NewForUpstream(m.UpstreamURL, p.Client)
	for _, doc := range cached {
		body, fromCache := doc.Body, true
		res, err := p.Gateway.FetchMetadataLiveThrottled(liveCtx, principal, apkregistry.MirrorArtifact(m, "", "", doc.Path), adapter)
		switch {
		case err != nil:
			slog.WarnContext(ctx, "apk name probe: upstream could not be asked", "registry_id", m.ID, "path", doc.Path, "err", err)
			ans.failed = true
		case res.Stale:
			ans.failed = true
		case res.StatusCode == http.StatusOK:
			body, fromCache = res.Body, false
		case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
			// The upstream no longer has this index.
			continue
		default:
			ans.failed = true
		}
		has, err := indexHas(body, name)
		if err != nil {
			slog.WarnContext(ctx, "apk name probe: index unreadable", "registry_id", m.ID, "path", doc.Path, "err", err)
			continue
		}
		if !has {
			continue
		}
		ans.found = true
		if !fromCache {
			ans.fromCache = false
			return ans
		}
		ans.fromCache = true
	}
	return ans
}

// indexHas reports whether the APKINDEX.tar.gz has a package called name.
func indexHas(body []byte, name string) (bool, error) {
	idx, err := apkfile.ParseIndex(bytes.NewReader(body))
	if err != nil {
		return false, err
	}
	for _, e := range idx.Entries {
		if e.Name == name {
			return true, nil
		}
	}
	return false, nil
}
