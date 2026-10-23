package cargohosted

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/cargopackage"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/cargo"
	"github.com/kurra-dev/kurra/internal/reservations"
)

const (
	// defaultProbeTimeout bounds the probe of one upstream, rate-limit waits
	// included.
	defaultProbeTimeout = 5 * time.Second
	// maxProbeMirrors bounds how many of a tenant's mirrors one probe asks.
	maxProbeMirrors = 50
	// probeConcurrency is how many upstreams are asked at once.
	probeConcurrency = 4
	// maxSeparators bounds how many '-' and '_' positions of a name are
	// tried in both spellings: 2^n index files are asked for.
	maxSeparators = 3
)

// Prober implements reservations.Prober for Cargo: it asks the sparse index
// of every Cargo mirror upstream of the tenant whether it has the crate's
// index file, using each mirror's own credential and the shared upstream
// client. An index names a crate in the spelling it was published with, and
// crates.io treats '-' and '_' as the same character, so each spelling of the
// name is asked for (the all-hyphen and all-underscore ones when the name has
// many separators). Mirrors that share an upstream and a credential are asked
// once. An upstream that cannot answer (an error, a timeout, a throttling
// window, any status but 200, 404, 410 and 451) is "unreachable", and then
// kurra's own records of that mirror decide: an index file it fetched (held in
// memory) or a .crate it cached.
type Prober struct {
	Registries registries.Store
	Gateway    *cache.Gateway
	// Client is the SSRF-guarded upstream client the mirrors use.
	Client *http.Client
	// Cache answers whether a mirror ever cached anything of a crate. Nil
	// leaves the in-memory index record as the only evidence.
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

// spellings returns the names an index may list the crate under: the name with
// each '-' or '_' either way (all combinations for a few separators, else the
// all-hyphen and the all-underscore spelling), lowercase, the hyphen spelling
// first.
func spellings(name string) []string {
	name = cargopackage.NameKey(name)
	var positions []int
	for i := range len(name) {
		if name[i] == '-' {
			positions = append(positions, i)
		}
	}
	if len(positions) == 0 {
		return []string{name}
	}
	if len(positions) > maxSeparators {
		return []string{name, strings.ReplaceAll(name, "-", "_")}
	}
	out := make([]string, 0, 1<<len(positions))
	for mask := range 1 << len(positions) {
		b := []byte(name)
		for bit, pos := range positions {
			if mask&(1<<bit) != 0 {
				b[pos] = '_'
			}
		}
		out = append(out, string(b))
	}
	return out
}

// mirrorGroups lists the tenant's active Cargo mirrors and groups them by
// upstream URL and credential.
func (p *Prober) mirrorGroups(ctx context.Context, tenantID string) ([]probeGroup, error) {
	var groups []probeGroup
	index := map[string]int{}
	total := 0
	cursor := ""
	for {
		page, err := p.Registries.List(ctx, tenantID, registries.ListFilter{
			Ecosystem: registries.Cargo, Kind: registries.KindMirror, State: registries.StateActive, Cursor: cursor,
		})
		if err != nil {
			return nil, err
		}
		for _, m := range page.Records {
			upstream := cargo.NormalizeIndexURL(m.UpstreamURL)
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
	names := spellings(name)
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
			answers[i].found, answers[i].failed, answers[i].fromCache = p.probeGroup(ctx, principal, g, names)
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

// probeGroup asks one upstream, through the group's first mirror, for each
// spelling of the name, and falls back to the cache records of every mirror of
// the group when a spelling could not be asked and none was found.
func (p *Prober) probeGroup(ctx context.Context, principal auth.Principal, g probeGroup, names []string) (found, failed []reservations.MirrorRef, fromCache bool) {
	lead := g.mirrors[0]
	timeout := p.Timeout
	if timeout <= 0 {
		timeout = defaultProbeTimeout
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	adapter := cargo.NewForUpstream(lead.UpstreamURL, p.Client)
	var askErr error
	for _, name := range names {
		exists, err := p.Gateway.ProbeExists(probeCtx, principal, mirrorArtifact(lead, name), adapter)
		if err != nil {
			askErr = err
			slog.WarnContext(ctx, "cargo name probe: upstream could not be asked", "registry_id", lead.ID, "name", name, "err", err)
			if probeCtx.Err() != nil {
				break
			}
			continue
		}
		if exists {
			return g.refs(), nil, false
		}
	}
	if askErr == nil {
		return nil, nil, false
	}

	failed = g.refs()
	for _, m := range g.mirrors {
		if p.hasCacheRecord(ctx, principal, m, names) {
			found = append(found, reservations.MirrorRef{ID: m.ID, Slug: m.Slug})
		}
	}
	return found, failed, len(found) > 0
}

// mirrorArtifact is the artifact a mirror serves name's index file as, the
// same one the mirror's own fetches use, so its cache records are found under
// it.
func mirrorArtifact(m registries.Registry, name string) registry.Artifact {
	return registry.Artifact{
		Ecosystem: "cargo", Name: name, RegistryID: m.ID, UpstreamCredentialID: m.UpstreamCredentialID,
	}
}

// hasCacheRecord reports whether the mirror ever served the crate under one of
// its spellings: an index file in the gateway's memory, or any .crate cached
// under the mirror's prefix.
func (p *Prober) hasCacheRecord(ctx context.Context, principal auth.Principal, m registries.Registry, names []string) bool {
	for _, name := range names {
		if p.Gateway.MetadataCached(principal, mirrorArtifact(m, name)) {
			return true
		}
		if p.Cache == nil {
			continue
		}
		prefix := registries.MirrorPrefix(m) + "cargo/" + name + "/"
		ok, err := p.Cache.HasPrefix(ctx, principal.TenantID, prefix)
		if err != nil {
			slog.WarnContext(ctx, "cargo name probe: cache lookup failed", "registry_id", m.ID, "name", name, "err", err)
			continue
		}
		if ok {
			return true
		}
	}
	return false
}
