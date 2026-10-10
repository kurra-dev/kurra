package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/helmrepo"
	"github.com/kurra-dev/kurra/internal/storage"
)

// helmIndexes holds the rewritten upstream indexes of classic Helm mirrors.
// An index is parsed once per upstream document, not once per request: the
// key names the registry (and so the tenant), its upstream URL and the
// document's digest, so another tenant never reaches an entry and an
// unchanged document is never parsed again.
var helmIndexes = helmrepo.NewIndexCache(helmrepo.DefaultCacheBytes)

// helmSidecarDir is the directory, under the registry's storage prefix, of the
// records kept for every chart a classic mirror has cached: the index entry it
// was fetched for and whether its bytes were checked against the index's
// digest.
const helmSidecarDir = "helm-entries/"

// helmSidecar is that record.
type helmSidecar struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	// URL is where the chart was fetched from.
	URL string `json:"url"`
	// Digest is the sha256 the index gave for the chart, empty when it gave
	// none.
	Digest string `json:"digest,omitempty"`
	// DigestVerified is false when the index gave no usable digest, so the
	// bytes were cached without a check.
	DigestVerified bool `json:"digest_verified"`
	// Entry is the chart's index entry, rewritten to kurra's own route: what
	// the mirror lists for a version the upstream has since pruned.
	Entry    string    `json:"entry"`
	CachedAt time.Time `json:"cached_at"`
}

func helmSidecarKey(registryID, name, version string) string {
	return registries.StoragePrefix(registryID) + helmSidecarDir + name + "/" + version + ".json"
}

// integrityStatus says whether a cached chart's bytes were checked against the
// digest its upstream's index gave.
type integrityStatus struct {
	// DigestVerified is false for a chart that was cached unchecked because the
	// index gave no usable digest.
	DigestVerified bool `json:"digest_verified"`
	// Digest is the sha256 the index gave, when it gave one.
	Digest  string `json:"digest,omitempty"`
	Warning string `json:"warning,omitempty"`
} //@name IntegrityStatus

// helmIntegrityForDetail reads the record kept next to a chart a classic
// mirror cached. It is nil for anything else, and for a chart with no record.
func helmIntegrityForDetail(ctx context.Context, deps Deps, tenantID string, rec catalog.Record) *integrityStatus {
	if rec.Ecosystem != "helm" || rec.UpstreamID == "" || !strings.HasSuffix(rec.Path, ".tgz") || deps.Gateway == nil {
		return nil
	}
	art := registry.Artifact{StorageKey: helmSidecarKey(rec.UpstreamID, rec.Name, rec.Version)}
	rc, err := deps.Gateway.GetDirect(ctx, auth.Principal{TenantID: tenantID}, art)
	if err != nil {
		return nil
	}
	defer func() { _ = rc.Close() }()
	var s helmSidecar
	if json.NewDecoder(io.LimitReader(rc, 1<<20)).Decode(&s) != nil {
		return nil
	}
	st := &integrityStatus{DigestVerified: s.DigestVerified, Digest: s.Digest}
	if !s.DigestVerified {
		st.Warning = "the upstream's index gave no digest for this chart, so its bytes were cached without a check"
	}
	return st
}

// helmClassicMirror reports a mirror served as a classic chart repository,
// as opposed to an OCI mirror, which has its own hostname.
func helmClassicMirror(reg registries.Registry) bool {
	return reg.Kind == registries.KindMirror && reg.Addressing == registries.AddressingPath
}

// helmMirrorAdapter builds the adapter for reg's own upstream. The URL was
// validated when the registry was written and is validated again at dial time
// by the upstream HTTP client.
func helmMirrorAdapter(deps Deps, reg registries.Registry) (*helmrepo.Adapter, bool) {
	if strings.TrimSpace(reg.UpstreamURL) == "" {
		return nil, false
	}
	a := helmrepo.NewForUpstream(reg.UpstreamURL, deps.UpstreamHTTPClient)
	a.ChartHosts = registries.HelmChartHosts(reg.Settings)
	return a, true
}

// helmMirrorArtifact is the artifact a classic mirror fetches through: scoped to
// the registry for the cache key and carrying the registry's own upstream
// credential.
func helmMirrorArtifact(reg registries.Registry, name, version, path string) registry.Artifact {
	return registry.Artifact{
		Ecosystem: "helm", Name: name, Version: version, Path: path,
		UpstreamID: reg.ID, RegistryID: reg.ID, UpstreamCredentialID: reg.UpstreamCredentialID,
	}
}

// helmMirrorDenied refuses (403, plain text) a chart that a reservation of the
// organisation's hosted registries covers, and reports whether it did. Chart
// references are repository-qualified, so the record of names once hosted does
// not feed this list: only explicit reservations do. It runs before any cache
// or upstream access, so a copy cached earlier is not served either. A failed
// lookup refuses too (502). The reason does not say which registry or tenant
// reserved the name.
func helmMirrorDenied(c *gin.Context, deps Deps, reg registries.Registry, name string) bool {
	if deps.MirrorDenier == nil {
		return false
	}
	den, err := deps.MirrorDenier.MirrorDenied(c.Request.Context(), PrincipalFrom(c).TenantID, registries.Helm, name, reg.Addressing)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "helm mirror deny lookup failed", "chart", name, "err", err)
		c.String(http.StatusBadGateway, "could not check whether this chart is reserved")
		return true
	}
	if den.Denied {
		c.String(den.Status, "chart %q is reserved by a hosted registry and is not served by mirror registries", name)
		return true
	}
	return false
}

// helmDeniedSet is the set of the index's chart names a mirror must refuse. A
// failed lookup answers 502 and reports false.
func helmDeniedSet(c *gin.Context, deps Deps, reg registries.Registry, names []string) (map[string]bool, bool) {
	if deps.MirrorDenier == nil || len(names) == 0 {
		return nil, true
	}
	ctx := c.Request.Context()
	tenantID := PrincipalFrom(c).TenantID
	denied := map[string]bool{}
	fail := func(err error) (map[string]bool, bool) {
		slog.WarnContext(ctx, "helm mirror deny lookup failed", "err", err)
		c.String(http.StatusBadGateway, "could not check which charts are reserved")
		return nil, false
	}
	if f, ok := deps.MirrorDenier.(mirrorDenyFilter); ok {
		pred, err := f.MirrorDenyFilter(ctx, tenantID, registries.Helm, reg.Addressing)
		if err != nil {
			return fail(err)
		}
		if pred != nil {
			for _, n := range names {
				if pred(n) {
					denied[n] = true
				}
			}
		}
		return denied, true
	}
	for _, n := range names {
		den, err := deps.MirrorDenier.MirrorDenied(ctx, tenantID, registries.Helm, n, reg.Addressing)
		if err != nil {
			return fail(err)
		}
		if den.Denied {
			denied[n] = true
		}
	}
	return denied, true
}

// helmMirrorIndex fetches the upstream's index through the gateway (served
// stale when the upstream is down) and returns it parsed and rewritten. On any
// failure it has answered the client and reports false: a missing credential or
// an upstream failure is a 502, a 404 is a 404, an upstream 401 or 403 is
// kurra's own credential being refused, so it is a 502 too, and a document that
// is not an index is a 502.
func helmMirrorIndex(c *gin.Context, deps Deps, reg registries.Registry, adapter *helmrepo.Adapter) (*helmrepo.Index, cache.MetadataResponse, bool) {
	principal := PrincipalFrom(c)
	art := helmMirrorArtifact(reg, "", "", helmrepo.IndexPath)
	res, err := deps.Gateway.FetchMetadataLiveThrottled(c.Request.Context(), principal, art, adapter)
	if err != nil {
		handleFetchError(c, deps, art, err)
		return nil, res, false
	}
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		c.String(http.StatusNotFound, "not found")
		return nil, res, false
	case http.StatusUnauthorized, http.StatusForbidden:
		slog.ErrorContext(c.Request.Context(), "helm upstream refused the request",
			"registry_id", reg.ID, "tenant_id", principal.TenantID, "status", res.StatusCode)
		recordHealthFailure(c, deps, principal, art)
		c.String(http.StatusBadGateway, "upstream refused the request")
		return nil, res, false
	default:
		slog.WarnContext(c.Request.Context(), "helm upstream answered unexpectedly", "registry_id", reg.ID, "status", res.StatusCode)
		c.String(http.StatusBadGateway, "upstream unavailable")
		return nil, res, false
	}
	sum := sha256.Sum256(res.Body)
	key := reg.ID + "\x00" + reg.UpstreamURL + "\x00" + hex.EncodeToString(sum[:])
	ix, err := helmIndexes.Get(key, func() (*helmrepo.Index, error) { return helmrepo.Parse(res.Body, reg.UpstreamURL) })
	if err != nil {
		slog.ErrorContext(c.Request.Context(), "helm upstream index could not be read",
			"registry_id", reg.ID, "tenant_id", principal.TenantID, "err", err)
		recordHealthFailure(c, deps, principal, art)
		c.String(http.StatusBadGateway, "kurra: the upstream's index could not be read\n")
		return nil, res, false
	}
	return ix, res, true
}

// serveHelmMirrorIndex answers GET /helm/<slug>/index.yaml of a classic
// mirror: the upstream's index with every chart URL pointing at this registry,
// minus the charts a reservation refuses and, when the mirror merges pruned
// versions, plus the cached versions the upstream no longer lists.
func serveHelmMirrorIndex(c *gin.Context, deps Deps, reg registries.Registry) {
	adapter, ok := helmMirrorAdapter(deps, reg)
	if !ok {
		c.String(http.StatusBadGateway, "mirror has no upstream")
		return
	}
	principal := PrincipalFrom(c)
	art := helmMirrorArtifact(reg, "", "", helmrepo.IndexPath)
	if !checkEcosystemEnabled(c, deps, principal, art) {
		return
	}
	ix, res, ok := helmMirrorIndex(c, deps, reg, adapter)
	if !ok {
		return
	}
	denied, ok := helmDeniedSet(c, deps, reg, ix.Names())
	if !ok {
		return
	}
	var extras []helmrepo.Extra
	if registries.HelmMergePrunedVersions(reg.Settings) {
		if extras, ok = helmMergedExtras(c, deps, reg); !ok {
			return
		}
	}
	out := ix.RenderFiltered(func(name string) bool { return denied[name] }, helmRefusedVersions(c, deps, principal, ix), extras)

	setStaleHeaders(c, res)
	sum := sha256.Sum256(out)
	c.Header("Cache-Control", "no-cache")
	serveBuffered(c, "text/yaml; charset=utf-8", responseValidators{ETag: `"` + hex.EncodeToString(sum[:16]) + `"`}, out)
}

// helmRefusedVersions reports the chart versions a download would refuse for
// the tenant, so the index leaves them out and Helm resolves another one. nil
// when nothing is refused or the lookup is unavailable: the download gate
// still refuses them.
func helmRefusedVersions(c *gin.Context, deps Deps, principal auth.Principal, ix *helmrepo.Index) func(name, version string) bool {
	lister, ok := deps.BlockedArtifacts.(blockindex.EcosystemLister)
	if !ok || principal.TenantID == "" {
		return nil
	}
	ctx := c.Request.Context()
	refused, err := lister.ActiveVersionsByEcosystem(ctx, principal.TenantID, registries.Helm)
	if err != nil {
		slog.WarnContext(ctx, "blocked chart versions lookup failed; listing them", "err", err)
		return nil
	}
	if len(refused) == 0 {
		return nil
	}
	set := make(map[[2]string]bool, len(refused))
	counted := map[string]bool{}
	for _, r := range refused {
		set[[2]string{r.Name, r.Version}] = true
		if _, listed := ix.Lookup(r.Name, r.Version); listed && !counted[r.Name] {
			counted[r.Name] = true
			recordListing(ctx, deps, principal, registry.Artifact{Ecosystem: registries.Helm, Name: r.Name})
		}
	}
	return func(name, version string) bool { return set[[2]string{name, version}] }
}

// helmSidecars remembers the sidecars already read. A sidecar never changes
// once written, so an entry is good until the process ends; the map is cleared
// when it grows past its bound.
var helmSidecars = struct {
	mu sync.Mutex
	m  map[string]helmrepo.Extra
}{m: map[string]helmrepo.Extra{}}

const maxRememberedSidecars = 50000

// helmMergedExtras lists the chart versions the mirror has cached, as entries
// to add to its index. A storage failure is answered with a 502 rather than
// leaving out versions a lockfile may pin.
func helmMergedExtras(c *gin.Context, deps Deps, reg registries.Registry) ([]helmrepo.Extra, bool) {
	ctx := c.Request.Context()
	principal := PrincipalFrom(c)
	fail := func(err error) ([]helmrepo.Extra, bool) {
		slog.ErrorContext(ctx, "helm mirror could not list its cached charts", "registry_id", reg.ID, "err", err)
		c.String(http.StatusBadGateway, "could not list the cached chart versions")
		return nil, false
	}
	store, err := deps.Gateway.TenantStorage(ctx, principal.TenantID)
	if err != nil {
		return fail(err)
	}
	ps, ok := store.(storage.PrefixStore)
	if !ok {
		return fail(errors.New("storage cannot list a prefix"))
	}
	prefix := registries.StoragePrefix(reg.ID) + helmSidecarDir
	var extras []helmrepo.Extra
	cursor := ""
	for {
		page, err := ps.ListPrefix(ctx, prefix, cursor, 1000)
		if err != nil {
			return fail(err)
		}
		for _, obj := range page.Objects {
			if !strings.HasSuffix(obj.Key, ".json") {
				continue
			}
			x, ok, err := helmReadSidecar(ctx, store, obj.Key)
			if err != nil {
				return fail(err)
			}
			if ok {
				extras = append(extras, x)
			}
		}
		if page.NextCursor == "" {
			return extras, true
		}
		cursor = page.NextCursor
	}
}

func helmReadSidecar(ctx context.Context, store storage.Store, key string) (helmrepo.Extra, bool, error) {
	helmSidecars.mu.Lock()
	x, ok := helmSidecars.m[key]
	helmSidecars.mu.Unlock()
	if ok {
		return x, true, nil
	}
	rc, err := store.Get(ctx, key)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return helmrepo.Extra{}, false, nil
		}
		return helmrepo.Extra{}, false, err
	}
	defer func() { _ = rc.Close() }()
	raw, err := io.ReadAll(io.LimitReader(rc, 1<<20))
	if err != nil {
		return helmrepo.Extra{}, false, err
	}
	var s helmSidecar
	if err := json.Unmarshal(raw, &s); err != nil || !helmrepo.ValidChartName(s.Name) || !helmrepo.ValidVersion(s.Version) || s.Entry == "" {
		// A record kurra cannot read is left out, not served.
		slog.WarnContext(ctx, "helm mirror skipped an unreadable chart record", "key", key)
		return helmrepo.Extra{}, false, nil
	}
	x = helmrepo.Extra{Name: s.Name, Version: s.Version, Fragment: []byte(s.Entry)}
	helmSidecars.mu.Lock()
	if len(helmSidecars.m) >= maxRememberedSidecars {
		clear(helmSidecars.m)
	}
	helmSidecars.m[key] = x
	helmSidecars.mu.Unlock()
	return x, true, nil
}

// serveHelmMirrorChart serves charts/<name>/<name>-<version>.tgz (and its
// .tgz.prov) of a classic mirror, cache-through under the registry's own
// storage prefix. The URL fetched on a miss is the one the upstream's index
// lists for that name and version, never one the client names. A chart already
// cached is served without asking the upstream for its index.
func serveHelmMirrorChart(c *gin.Context, deps Deps, reg registries.Registry, name, version string, prov bool) {
	if !helmrepo.ValidChartName(name) || !helmrepo.ValidVersion(version) {
		c.String(http.StatusNotFound, "not found")
		return
	}
	if helmMirrorDenied(c, deps, reg, name) {
		return
	}
	adapter, ok := helmMirrorAdapter(deps, reg)
	if !ok {
		c.String(http.StatusBadGateway, "mirror has no upstream")
		return
	}
	principal := PrincipalFrom(c)
	file := helmrepo.ChartFile(name, version)
	if prov {
		file += ".prov"
	}
	art := helmMirrorArtifact(reg, name, version, file)
	art.StorageKey = registries.MirrorPrefix(reg) + art.CacheKey()
	if !checkEcosystemEnabled(c, deps, principal, art) || !checkReputationGate(c, deps, principal, art) {
		return
	}

	cached, err := deps.Gateway.ExistsDirect(c.Request.Context(), principal, art)
	if !handleFetchError(c, deps, art, err) {
		return
	}
	var entry *helmrepo.Entry
	if !cached {
		ix, _, ok := helmMirrorIndex(c, deps, reg, adapter)
		if !ok {
			return
		}
		if entry, ok = ix.Lookup(name, version); !ok {
			c.String(http.StatusNotFound, "not found")
			return
		}
		target := entry.Source.URL
		if prov {
			target += ".prov"
		} else {
			// The index's digest is the one integrity check on the way: Helm
			// does not verify it itself.
			art.ExpectedSHA256 = entry.Source.Digest
		}
		adapter.Resolve = func(context.Context, registry.Artifact) (string, error) { return target, nil }
	}

	if c.Request.Method == http.MethodHead {
		c.Header("Content-Type", helmChartContentType(prov))
		if writeHeadFromStat(c, deps, principal, art, adapter) {
			return
		}
	}
	// A classic chart repository is proxy only (its capability refuses
	// redirect), so this always streams; it still goes through Deliver like
	// every other mirror route.
	d, err := deps.Gateway.Deliver(c.Request.Context(), principal, art, adapter, deliverOptions(c, deps, principal, art, registries.RouteArtifact, nil))
	if errors.Is(err, helmrepo.ErrChartHostNotAllowed) {
		slog.WarnContext(c.Request.Context(), "helm chart is on a host the mirror does not list", "registry_id", reg.ID, "chart", name, "version", version)
		c.String(http.StatusForbidden, "the chart is hosted on a host this mirror does not list; add it to the registry's chart_hosts setting")
		return
	}
	if !handleFetchError(c, deps, art, err, http.StatusNotFound) {
		return
	}
	if d.Redirect != nil {
		writeRedirect(c, deps, principal, art, *d.Redirect, d.Hit)
		return
	}
	defer func() { _ = d.Body.Close() }()

	if entry != nil && !d.Hit && !prov {
		helmRecordSidecar(c, deps, reg, entry)
	}
	c.Header("Content-Type", helmChartContentType(prov))
	if c.Request.Method == http.MethodHead {
		writeHeadForStream(c, d.Body)
		return
	}
	streamFetched(c, deps, principal, art, d.Body, d.Hit)
}

// helmChartContentType is the media type of a chart archive, or of its
// provenance file.
func helmChartContentType(prov bool) string {
	if prov {
		return "text/plain; charset=utf-8"
	}
	return "application/gzip"
}

// helmRecordSidecar writes the record of a chart that was just cached. A chart
// whose index entry has no digest was cached unchecked, which is logged once
// here, when it is first cached.
func helmRecordSidecar(c *gin.Context, deps Deps, reg registries.Registry, e *helmrepo.Entry) {
	ctx := c.Request.Context()
	principal := PrincipalFrom(c)
	s := helmSidecar{
		Name: e.Name, Version: e.Version, URL: e.Source.URL, Digest: e.Source.Digest,
		DigestVerified: e.Source.Digest != "", Entry: string(e.Fragment()), CachedAt: time.Now().UTC(),
	}
	raw, err := json.Marshal(s)
	if err == nil {
		sidecar := registry.Artifact{StorageKey: helmSidecarKey(reg.ID, e.Name, e.Version)}
		_, err = deps.Gateway.PutDirect(ctx, principal, sidecar, bytes.NewReader(raw))
	}
	if err != nil {
		slog.WarnContext(ctx, "helm mirror could not record a cached chart", "registry_id", reg.ID, "chart", e.Name, "version", e.Version, "err", err)
	}
	if !s.DigestVerified {
		slog.WarnContext(ctx, "helm chart cached without a digest to check it against",
			"registry_id", reg.ID, "tenant_id", principal.TenantID, "chart", e.Name, "version", e.Version)
	}
}
