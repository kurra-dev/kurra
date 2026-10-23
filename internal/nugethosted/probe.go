package nugethosted

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/nugetpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/nuget"
	"github.com/kurra-dev/kurra/internal/reservations"
)

const (
	// defaultProbeTimeout bounds the probe of one upstream, rate-limit waits
	// and the service index request included.
	defaultProbeTimeout = 5 * time.Second
	// maxProbeMirrors bounds how many of a tenant's mirrors one probe asks.
	maxProbeMirrors = 50
	// probeConcurrency is how many upstreams are asked at once.
	probeConcurrency = 4
)

// Prober implements reservations.Prober for NuGet: it asks every NuGet mirror
// upstream of the tenant for the package id's flat-container version list
// (GET {PackageBaseAddress}{lowercase id}/index.json, the address read from
// the upstream's service index), using each mirror's own credential and the
// shared upstream client. Mirrors that share an upstream and a credential are
// asked once. An upstream that cannot answer (an error, a timeout, a
// throttling window, any status but 200 and 404) is "unreachable", and then
// kurra's own records of that mirror decide: a version list or registration
// document it fetched (held in memory) or a file it cached.
type Prober struct {
	Registries registries.Store
	Gateway    *cache.Gateway
	// Client is the SSRF-guarded upstream client the mirrors use.
	Client *http.Client
	// Cache answers whether a mirror ever cached a file of a package. Nil
	// leaves the in-memory document records as the only evidence.
	Cache catalog.PrefixChecker
	// Timeout bounds the probe of one upstream; zero means
	// defaultProbeTimeout.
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

// mirrorGroups lists the tenant's active NuGet mirrors and groups them by
// service index URL and credential.
func (p *Prober) mirrorGroups(ctx context.Context, tenantID string) ([]probeGroup, error) {
	var groups []probeGroup
	index := map[string]int{}
	total := 0
	cursor := ""
	for {
		page, err := p.Registries.List(ctx, tenantID, registries.ListFilter{
			Ecosystem: registries.NuGet, Kind: registries.KindMirror, State: registries.StateActive, Cursor: cursor,
		})
		if err != nil {
			return nil, err
		}
		for _, m := range page.Records {
			upstream := strings.TrimSpace(m.UpstreamURL)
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
func (p *Prober) Probe(ctx context.Context, organizationID, tenantID string, ecosystem ecosystem.Ecosystem, name string) (reservations.ProbeResult, error) {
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

// probeGroup asks one upstream, through the group's first mirror, for the id,
// and falls back to the cache records of every mirror of the group when it
// could not be asked.
func (p *Prober) probeGroup(ctx context.Context, principal auth.Principal, g probeGroup, id string) (found, failed []reservations.MirrorRef, fromCache bool) {
	lead := g.mirrors[0]
	timeout := p.Timeout
	if timeout <= 0 {
		timeout = defaultProbeTimeout
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	adapter := nuget.NewForUpstream(lead.UpstreamURL, p.Client)
	exists, err := p.Gateway.ProbeExists(probeCtx, principal, mirrorArtifact(lead, id, nuget.VersionsPath), adapter)
	if err == nil {
		if exists {
			return g.refs(), nil, false
		}
		return nil, nil, false
	}
	slog.WarnContext(ctx, "nuget id probe: upstream could not be asked", "registry_id", lead.ID, "id", id, "err", err)

	failed = g.refs()
	for _, m := range g.mirrors {
		if p.hasCacheRecord(ctx, principal, m, id) {
			found = append(found, reservations.MirrorRef{ID: m.ID, Slug: m.Slug})
		}
	}
	return found, failed, len(found) > 0
}

// mirrorArtifact is the artifact a mirror fetches through, the same one its
// own requests use, so its cache records are found under it. path is empty
// for a file's directory.
func mirrorArtifact(m registries.Registry, id, path string) registry.Artifact {
	return registry.Artifact{
		Ecosystem: "nuget", Name: id, Path: path, RegistryID: m.ID, UpstreamCredentialID: m.UpstreamCredentialID,
	}
}

// hasCacheRecord reports whether the mirror ever served the id: a version list
// or registration document in the gateway's memory, or a file cached under the
// id's directory in the mirror's prefix. Mirrors fetch under the lowercase id,
// which is how NuGet clients ask.
func (p *Prober) hasCacheRecord(ctx context.Context, principal auth.Principal, m registries.Registry, id string) bool {
	id = nugetpackage.IDKey(id)
	for _, path := range []string{nuget.VersionsPath, nuget.RegistrationDir + "index.json", nuget.RegistrationSemVer2Dir + "index.json"} {
		if p.Gateway.MetadataCached(principal, mirrorArtifact(m, id, path)) {
			return true
		}
	}
	if p.Cache == nil {
		return false
	}
	prefix := registries.MirrorPrefix(m) + mirrorArtifact(m, id, "").CacheKey()
	ok, err := p.Cache.HasPrefix(ctx, principal.TenantID, prefix)
	if err != nil {
		slog.WarnContext(ctx, "nuget id probe: cache lookup failed", "registry_id", m.ID, "id", id, "err", err)
		return false
	}
	return ok
}
