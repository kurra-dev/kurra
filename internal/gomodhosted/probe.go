package gomodhosted

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/module"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/gomod"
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
)

// Prober implements reservations.Prober for Go modules: it asks every Go
// mirror upstream of the tenant for the module's version list
// (GET /<module>/@v/list), using each mirror's own credential and the shared
// upstream client. A module proxy looks a module up by its path with capitals
// escaped, so an upload asks for the path as uploaded and, when it differs,
// in lowercase. Mirrors that share an upstream and a credential are asked
// once. An upstream that cannot answer (an error, a timeout, a throttling
// window, any status but 200, 404 and 410) is "unreachable", and then kurra's
// own records of that mirror decide: a version list it fetched (held in
// memory) or a file of the module it cached.
type Prober struct {
	Registries registries.Store
	Gateway    *cache.Gateway
	// Client is the SSRF-guarded upstream client the mirrors use.
	Client *http.Client
	// Cache answers whether a mirror ever cached a file of a module. Nil
	// leaves the in-memory list record as the only evidence.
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

// spellings returns the module paths the upstream is asked for: the path as
// given, then its lowercase form when that differs. A path that is not a
// valid module path is asked for in no spelling.
func spellings(modulePath string) []string {
	var out []string
	for _, p := range []string{modulePath, strings.ToLower(modulePath)} {
		if module.CheckPath(p) != nil || (len(out) > 0 && out[0] == p) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// mirrorGroups lists the tenant's active Go mirrors and groups them by
// upstream URL and credential.
func (p *Prober) mirrorGroups(ctx context.Context, tenantID string) ([]probeGroup, error) {
	var groups []probeGroup
	index := map[string]int{}
	total := 0
	cursor := ""
	for {
		page, err := p.Registries.List(ctx, tenantID, registries.ListFilter{
			Ecosystem: registries.Go, Kind: registries.KindMirror, State: registries.StateActive, Cursor: cursor,
		})
		if err != nil {
			return nil, err
		}
		for _, m := range page.Records {
			upstream := strings.TrimRight(strings.TrimSpace(m.UpstreamURL), "/")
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

// spellingKey carries the path a module was uploaded under to the prober: the
// guardrail hands it the lowercase name key, but the upstream looks a module
// up in its own letter case.
type spellingKey struct{}

func withSpelling(ctx context.Context, modulePath string) context.Context {
	return context.WithValue(ctx, spellingKey{}, modulePath)
}

// Probe implements reservations.Prober.
func (p *Prober) Probe(ctx context.Context, organizationID, tenantID string, ecosystem ecosystem.Ecosystem, name string) (reservations.ProbeResult, error) {
	if given, _ := ctx.Value(spellingKey{}).(string); given != "" && strings.ToLower(given) == name {
		name = given
	}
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
// spelling of the path, and falls back to the cache records of every mirror of
// the group when a spelling could not be asked and none was found.
func (p *Prober) probeGroup(ctx context.Context, principal auth.Principal, g probeGroup, names []string) (found, failed []reservations.MirrorRef, fromCache bool) {
	lead := g.mirrors[0]
	timeout := p.Timeout
	if timeout <= 0 {
		timeout = defaultProbeTimeout
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	adapter := gomod.NewForUpstream(lead.UpstreamURL, p.Client)
	var askErr error
	for _, name := range names {
		exists, err := p.Gateway.ProbeExists(probeCtx, principal, mirrorArtifact(lead, name, "@v/list"), adapter)
		if err != nil {
			askErr = err
			slog.WarnContext(ctx, "go name probe: upstream could not be asked", "registry_id", lead.ID, "module", name, "err", err)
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

// mirrorArtifact is the artifact a mirror fetches through, the same one its
// own requests use, so its cache records are found under it. name is the
// module path.
func mirrorArtifact(m registries.Registry, name, path string) registry.Artifact {
	return registry.Artifact{
		Ecosystem: "go", Name: name, Path: path, RegistryID: m.ID, UpstreamCredentialID: m.UpstreamCredentialID,
	}
}

// hasCacheRecord reports whether the mirror ever served the module under one
// of the spellings: a version list or latest document in the gateway's memory,
// or a .info, .mod or .zip cached under the mirror's prefix. A cached file
// sits under the module path followed by its version, which starts with "v"
// and a digit; a module whose own path continues with such an element
// (example.com/m/v2) is indistinguishable from a version of the shorter path
// and counts as a record too, which only matters when the upstream could not
// be asked.
func (p *Prober) hasCacheRecord(ctx context.Context, principal auth.Principal, m registries.Registry, names []string) bool {
	for _, name := range names {
		for _, meta := range []string{"@v/list", "@latest"} {
			if p.Gateway.MetadataCached(principal, mirrorArtifact(m, name, meta)) {
				return true
			}
		}
		if p.Cache == nil {
			continue
		}
		base := registries.MirrorPrefix(m) + gomod.ObjectKey(m.ID, name, "", "") + "v"
		for digit := '0'; digit <= '9'; digit++ {
			ok, err := p.Cache.HasPrefix(ctx, principal.TenantID, base+string(digit))
			if err != nil {
				slog.WarnContext(ctx, "go name probe: cache lookup failed", "registry_id", m.ID, "module", name, "err", err)
				break
			}
			if ok {
				return true
			}
		}
	}
	return false
}
