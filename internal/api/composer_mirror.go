package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	composerregistry "github.com/kurra-dev/kurra/internal/registry/composer"
)

// composerDistURLPurpose scopes the opaque dist tokens, see
// registry.EncodeOpaqueUpstreamURL. composerDistPurpose adds the registry and
// package a token was minted for, so it opens that download only.
const composerDistURLPurpose = "composer-dist"

// composerAdvisoryPath is the repo-relative route kurra serves Composer's
// security-advisory API on.
const composerAdvisoryPath = "api/security-advisories"

const (
	composerAdvisoryMaxRequest  = 1 << 20
	composerAdvisoryMaxResponse = 16 << 20
)

// composerRateLimitedMessage is the body of a 503 for a rate-limited dist
// download.
const composerRateLimitedMessage = "upstream is rate limiting kurra, retry later. " +
	"Dist downloads from GitHub without a token are limited to 60 requests per hour per egress address; " +
	"packages already cached are not affected."

var (
	// composerP2Route is a provider document path; the groups are the
	// vendor, the package and the optional ~dev marker.
	composerP2Route = regexp.MustCompile(`^p2/([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+?)(~dev)?\.json$`)
	// composerDistRefRoute is a download named by the dist's own reference.
	composerDistRefRoute = regexp.MustCompile(`^dists/([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)/([A-Za-z0-9._-]{1,128})\.([a-z]+)$`)
	// composerDistTokenRoute is a download named by a signed token.
	composerDistTokenRoute = regexp.MustCompile(`^dist/([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)/([A-Za-z0-9._=-]+)$`)
	composerNameRe         = regexp.MustCompile(`^[a-z0-9_.-]+/[a-z0-9_.-]+$`)
	composerRefRe          = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
)

// composerDistTypes are the archive types a reference-addressed download may
// carry.
var composerDistTypes = map[string]bool{"zip": true, "tar": true, "gzip": true, "tgz": true, "rar": true, "xz": true, "phar": true}

func composerDistPurpose(registryID, name string) string {
	return composerDistURLPurpose + ":" + registryID + ":" + name
}

// mirrorDenyFilter is implemented by a MirrorDenier that can decide a whole
// list of names with one read of the reservations and the ever-hosted record
// (reservations.Denier does).
type mirrorDenyFilter interface {
	MirrorDenyFilter(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, addressing registries.Addressing) (func(name string) bool, error)
}

// composerMirrorArtifact is the artifact a mirror fetches through: scoped to
// the registry for the cache key and carrying the registry's own upstream
// credential.
func composerMirrorArtifact(reg registries.Registry, path string) registry.Artifact {
	return registry.Artifact{
		Ecosystem:            "composer",
		Path:                 path,
		RegistryID:           reg.ID,
		UpstreamCredentialID: reg.UpstreamCredentialID,
	}
}

// composerMirrorAdapter builds the adapter for reg's own upstream. The URL
// was validated when the registry was written and again at dial time by the
// upstream HTTP client.
func composerMirrorAdapter(deps Deps, reg registries.Registry) (*composerregistry.Adapter, bool) {
	if strings.TrimSpace(reg.UpstreamURL) == "" {
		return nil, false
	}
	return composerregistry.NewForUpstream(reg.UpstreamURL, deps.UpstreamHTTPClient), true
}

// checkComposerMirrorDenied refuses (the denial's status, plain text) a
// package the organisation's hosted registries reserve or the tenant has ever
// hosted, and reports whether the request may continue. It runs before any
// cache or upstream access, so a copy cached earlier, or a stale document, is
// not served either. A failed lookup refuses too (502). The reason does not
// say which registry or tenant reserved the name.
func checkComposerMirrorDenied(c *gin.Context, deps Deps, principal auth.Principal, reg registries.Registry, name string) bool {
	if deps.MirrorDenier == nil {
		return true
	}
	den, err := deps.MirrorDenier.MirrorDenied(c.Request.Context(), principal.TenantID, ecosystem.Composer, name, reg.Addressing)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "composer mirror deny lookup failed", "package", name, "err", err)
		c.String(http.StatusBadGateway, "could not check whether this package is reserved")
		return false
	}
	if den.Denied {
		writeRefusal(c, registry.Artifact{Ecosystem: string(ecosystem.Composer)}, den.Status, reservedMessage(fmt.Sprintf("package %q", name)))
		return false
	}
	return true
}

// serveComposerMirror serves rest, the path after the slug, from the mirror
// reg.
func serveComposerMirror(c *gin.Context, deps Deps, reg registries.Registry, rest string) {
	adapter, ok := composerMirrorAdapter(deps, reg)
	if !ok {
		c.String(http.StatusBadGateway, "mirror has no upstream")
		return
	}
	switch {
	case rest == "packages.json":
		composerProxyPackagesRoot(c, deps, adapter, reg)
	case strings.HasPrefix(rest, "p2/"):
		composerProxyP2(c, deps, adapter, reg, rest)
	case rest == composerAdvisoryPath:
		composerServeAdvisories(c, deps, adapter, reg)
	case strings.HasPrefix(rest, "dists/"):
		composerServeDistByReference(c, deps, adapter, reg, rest)
	case strings.HasPrefix(rest, "dist/"):
		composerServeDistByToken(c, deps, adapter, reg, rest)
	default:
		c.String(http.StatusNotFound, "unknown composer route")
	}
}

// composerMirrorMetadata fetches a document through the gateway, served stale
// when the upstream is down. It reports whether res is a 200 to use; on
// anything else it has answered the client: a missing credential or an
// upstream failure is a 502, a 404 is a 404, and an upstream 401 or 403 is
// kurra's own credential being refused, so it is a 502 too and does not tell
// Composer its own token is bad.
func composerMirrorMetadata(c *gin.Context, deps Deps, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (cache.MetadataResponse, bool) {
	res, err := deps.Gateway.FetchMetadataLiveStale(c.Request.Context(), principal, art, adapter)
	if err != nil {
		if errors.Is(err, cache.ErrCredentialUnavailable) {
			logCredentialUnavailable(c, art, err)
			c.String(http.StatusBadGateway, "upstream credential unavailable")
			return res, false
		}
		slog.WarnContext(c.Request.Context(), "composer upstream fetch failed", "path", art.Path, "err", err)
		c.String(http.StatusBadGateway, "upstream unavailable")
		return res, false
	}
	switch res.StatusCode {
	case http.StatusOK:
		return res, true
	case http.StatusNotFound:
		c.String(http.StatusNotFound, "not found")
	case http.StatusUnauthorized, http.StatusForbidden:
		slog.ErrorContext(c.Request.Context(), "composer upstream refused the request",
			"path", art.Path, "tenant_id", principal.TenantID, "status", res.StatusCode)
		c.String(http.StatusBadGateway, "upstream refused the request")
	default:
		slog.WarnContext(c.Request.Context(), "composer upstream answered unexpectedly", "path", art.Path, "status", res.StatusCode)
		c.String(http.StatusBadGateway, "upstream unavailable")
	}
	return res, false
}

// composerProxyPackagesRoot live-proxies a repo's root packages.json and
// rewrites it to point at this registry's own routes — see
// rewriteComposerPackagesRoot.
func composerProxyPackagesRoot(c *gin.Context, deps Deps, adapter *composerregistry.Adapter, reg registries.Registry) {
	principal := PrincipalFrom(c)
	art := composerMirrorArtifact(reg, "packages.json")
	if !checkEcosystemEnabled(c, deps, principal, art) || !checkReputationGate(c, deps, principal, art) {
		return
	}
	res, ok := composerMirrorMetadata(c, deps, principal, art, adapter)
	if !ok {
		return
	}
	rewritten, ok := rewriteOrFail(c, "composer", res.Body, func(b []byte) ([]byte, error) {
		return rewriteComposerPackagesRoot(b, RegistryPublicURL(c, deps.BaseURL, reg))
	})
	if !ok {
		return
	}
	serveComposerMirrorDoc(c, res, rewritten)
}

// serveComposerMirrorDoc writes a rewritten document with an ETag derived from
// its bytes, so Composer's revalidation is a 304 when nothing changed. The
// upstream's own validators are not passed on: the body is not the upstream's.
func serveComposerMirrorDoc(c *gin.Context, res cache.MetadataResponse, body []byte) {
	setStaleHeaders(c, res)
	sum := sha256.Sum256(body)
	serveBuffered(c, "application/json", responseValidators{ETag: `"` + hex.EncodeToString(sum[:16]) + `"`}, body)
}

// composerProxyP2 live-proxies a p2/{vendor}/{package}[~dev].json provider
// document and rewrites every dist.url it contains — see
// rewriteComposerP2DistURLs.
func composerProxyP2(c *gin.Context, deps Deps, adapter *composerregistry.Adapter, reg registries.Registry, path string) {
	m := composerP2Route.FindStringSubmatch(path)
	if m == nil {
		c.String(http.StatusNotFound, "unknown composer route")
		return
	}
	principal := PrincipalFrom(c)
	name := strings.ToLower(m[1] + "/" + m[2])
	if !checkComposerMirrorDenied(c, deps, principal, reg, name) {
		return
	}
	art := composerMirrorArtifact(reg, path)
	// The reputation check judges the package's name. It is given on a copy:
	// the metadata cache is keyed by the artifact, and the dist handler reads
	// this same document through an artifact without a name.
	named := art
	named.Name = name
	if !checkEcosystemEnabled(c, deps, principal, art) || !checkReputationGate(c, deps, principal, named) {
		return
	}
	res, ok := composerMirrorMetadata(c, deps, principal, art, adapter)
	if !ok {
		return
	}
	rewritten, ok := rewriteOrFail(c, "composer", res.Body, func(b []byte) ([]byte, error) {
		out, err := rewriteComposerP2DistURLs(b, RegistryPublicURL(c, deps.BaseURL, reg), reg.ID, principal.TenantID)
		if err != nil || !deps.Gateway.HasBlocklist() {
			return out, err
		}
		return composerDropBlocked(out, func(pkg string, versions []string) func(string) string {
			mark, _ := BlocklistMarks(c.Request.Context(), deps.Gateway, principal, composerMirrorNamed(reg, pkg), versions)
			return mark
		})
	})
	if !ok {
		return
	}
	serveComposerMirrorDoc(c, res, rewritten)
}

// composerServeDistByReference serves dists/{vendor}/{package}/{reference}.{type}.
// The object is cached under the registry's prefix; on a miss the package's
// provider documents are read to find the URL the upstream names for that
// reference, so only a URL the upstream itself lists is ever fetched.
func composerServeDistByReference(c *gin.Context, deps Deps, adapter *composerregistry.Adapter, reg registries.Registry, rest string) {
	m := composerDistRefRoute.FindStringSubmatch(rest)
	if m == nil || !composerDistTypes[m[4]] {
		c.String(http.StatusNotFound, "unknown composer route")
		return
	}
	name := strings.ToLower(m[1] + "/" + m[2])
	ref, typ := m[3], m[4]
	principal := PrincipalFrom(c)
	if !checkComposerMirrorDenied(c, deps, principal, reg, name) {
		return
	}

	art := composerMirrorArtifact(reg, "dists/"+name+"/"+ref+"."+typ)
	art.StorageKey = registries.MirrorPrefix(reg) + art.CacheKey()
	art.Name = name // after the storage key, which is fixed without it
	if !composerDistNameGates(c, deps, principal, art) {
		return
	}
	adapter.Resolve = func(ctx context.Context, _ registry.Artifact) (string, error) {
		for _, suffix := range []string{"", "~dev"} {
			doc := composerMirrorArtifact(reg, "p2/"+name+suffix+".json")
			res, err := deps.Gateway.FetchMetadataLiveStale(ctx, principal, doc, adapter)
			if err != nil {
				return "", err
			}
			switch res.StatusCode {
			case http.StatusOK:
				if u, ok := composerFindDist(res.Body, name, ref, typ); ok {
					return u, nil
				}
			case http.StatusNotFound:
			default:
				return "", fmt.Errorf("composer: provider document %s answered %d", doc.Path, res.StatusCode)
			}
		}
		return "", composerregistry.ErrDistNotFound
	}
	composerSetDistVersion(c, deps, principal, reg, adapter, &art, name, func(dist map[string]any) bool {
		r, _ := dist["reference"].(string)
		t, _ := dist["type"].(string)
		return r == ref && t == typ
	})
	composerServeDist(c, deps, reg, art, adapter)
}

// composerServeDistByToken serves dist/{vendor}/{package}/{token}, the form
// used for a dist with no usable reference. The token carries the real URL and
// is valid only for the registry and package it was minted for, and for the
// tenant that asked.
func composerServeDistByToken(c *gin.Context, deps Deps, adapter *composerregistry.Adapter, reg registries.Registry, rest string) {
	m := composerDistTokenRoute.FindStringSubmatch(rest)
	if m == nil {
		c.String(http.StatusBadRequest, "invalid composer path")
		return
	}
	name := strings.ToLower(m[1] + "/" + m[2])
	principal := PrincipalFrom(c)
	if !checkComposerMirrorDenied(c, deps, principal, reg, name) {
		return
	}
	upstreamURL, tenantID, err := registry.DecodeOpaqueUpstreamURL(composerDistPurpose(reg.ID, name), m[3])
	if err != nil {
		c.String(http.StatusUnauthorized, "invalid or expired dist token")
		return
	}
	if tenantID != principal.TenantID {
		c.String(http.StatusForbidden, "dist token issued for a different tenant")
		return
	}
	u, err := url.Parse(upstreamURL)
	if err != nil || u.Host == "" {
		c.String(http.StatusBadGateway, "invalid dist url")
		return
	}
	adapter.RateHost = u.Host
	art := composerMirrorArtifact(reg, upstreamURL)
	art.StorageKey = registries.MirrorPrefix(reg) + art.CacheKey()
	art.Name = name // after the storage key, which is fixed without it
	if !composerDistNameGates(c, deps, principal, art) {
		return
	}
	composerSetDistVersion(c, deps, principal, reg, adapter, &art, name, func(dist map[string]any) bool {
		u, _ := dist["url"].(string)
		return u == upstreamURL
	})
	composerServeDist(c, deps, reg, art, adapter)
}

// composerSetDistVersion names a dist's package and version on art, as the
// provider document lists them, so the advisory gate and the catalog can act
// on a download that carries only a commit reference. The storage key is
// already fixed and does not change. With no gate configured it is done only
// for a dist not yet cached, which is when the catalog records it, so a cached
// dist is served without asking the repository; a lookup that fails leaves the
// version empty and the download unchecked.
func composerSetDistVersion(c *gin.Context, deps Deps, principal auth.Principal, reg registries.Registry, adapter *composerregistry.Adapter, art *registry.Artifact, name string, match func(dist map[string]any) bool) {
	ctx := c.Request.Context()
	if deps.Gateway.Blocklist == nil {
		if cached, err := deps.Gateway.ExistsDirect(ctx, principal, *art); err != nil || cached {
			return
		}
	}
	for _, suffix := range []string{"", "~dev"} {
		doc := composerMirrorArtifact(reg, "p2/"+name+suffix+".json")
		res, err := deps.Gateway.FetchMetadataLiveStale(ctx, principal, doc, adapter)
		if err != nil {
			slog.WarnContext(ctx, "composer dist version lookup failed", "path", doc.Path, "err", err)
			return
		}
		if res.StatusCode != http.StatusOK {
			continue
		}
		if version, ok := composerFindDistVersion(res.Body, name, match); ok {
			art.Name = name
			art.Version = version
			return
		}
	}
}

// composerDistNameGates runs the controls that need only the package's name,
// before the provider document is read for the version: a package refused by
// its name must not cost the upstream a request.
func composerDistNameGates(c *gin.Context, deps Deps, principal auth.Principal, art registry.Artifact) bool {
	return checkEcosystemEnabled(c, deps, principal, art) && checkReputationGate(c, deps, principal, art)
}

// composerServeDist fetches a dist through the cache and streams it. The
// registry's credential reaches only the repository's own origin (see
// composerregistry.Adapter.FetchWithCredential). A rate-limited upstream is a
// 503 with Retry-After, which Composer retries.
func composerServeDist(c *gin.Context, deps Deps, reg registries.Registry, art registry.Artifact, adapter registry.Adapter) {
	principal := PrincipalFrom(c)
	if c.Request.Method == http.MethodHead && writeHeadFromStat(c, deps, principal, art, adapter) {
		return
	}
	d, err := deps.Gateway.Deliver(c.Request.Context(), principal, art, adapter, deliverOptions(c, deps, principal, art, registries.RouteArtifact))
	if composerDistRateLimited(c, reg, principal, err) {
		return
	}
	noteOpenFailure(c, err, artifactStream(art, false))
	if !handleFetchError(c, deps, art, err, http.StatusNotFound) {
		return
	}
	if d.Redirect != nil {
		writeRedirect(c, deps, principal, art, d)
		return
	}
	defer func() { _ = d.Body.Close() }()
	setContentLength(c, d)
	streamFetched(c, deps, principal, art, d.Body, d)
}

// composerDistRateLimited answers a download the upstream rate-limited, or
// that kurra is holding back because it was, and reports whether it did.
func composerDistRateLimited(c *gin.Context, reg registries.Registry, principal auth.Principal, err error) bool {
	var wait time.Duration
	var st *registry.ErrUpstreamStatus
	var backoff *cache.ErrUpstreamBackoff
	switch {
	case errors.As(err, &st) && (st.StatusCode == http.StatusServiceUnavailable || st.StatusCode == http.StatusTooManyRequests):
		wait = st.RetryAfter
	case errors.As(err, &backoff):
		wait = backoff.RetryAfter
	default:
		return false
	}
	retry := int64((wait + time.Second - 1) / time.Second)
	slog.WarnContext(c.Request.Context(), "composer dist rate limited", "registry_id", reg.ID, "tenant_id", principal.TenantID, "retry_after_seconds", retry)
	c.Header("Retry-After", strconv.FormatInt(max(retry, 1), 10))
	c.String(http.StatusServiceUnavailable, composerRateLimitedMessage)
	return true
}

// composerServeAdvisories serves Composer's security-advisory API
// (packages[] by GET or form POST) in place of the upstream's own api-url,
// which rewriteComposerPackagesRoot points here. Composer sends every required
// name to that URL, so a name the tenant hosts, an organisation reservation
// covers or the tenant has ever hosted is dropped (answered with no advisories)
// before the rest are POSTed to the upstream's advertised api-url.
func composerServeAdvisories(c *gin.Context, deps Deps, adapter *composerregistry.Adapter, reg registries.Registry) {
	ctx := c.Request.Context()
	principal := PrincipalFrom(c)

	LimitBody(c, composerAdvisoryMaxRequest)
	if err := c.Request.ParseForm(); err != nil { //nolint:forbidigo // bounded and time-limited by the LimitBody call above
		c.String(http.StatusBadRequest, "invalid advisory request")
		return
	}
	seen := make(map[string]bool)
	var names []string
	for key, values := range c.Request.Form {
		if key != "packages" && !strings.HasPrefix(key, "packages[") {
			continue
		}
		for _, name := range values {
			if name != "" && !seen[name] {
				seen[name] = true
				names = append(names, name)
			}
		}
	}

	if deps.ComposerHosted != nil && len(names) > 0 {
		hosted, err := deps.ComposerHosted.HostedNames(ctx, principal.TenantID, names)
		if err != nil {
			slog.WarnContext(ctx, "composer advisory hosted-name lookup failed", "err", err)
			c.String(http.StatusBadGateway, "upstream unavailable")
			return
		}
		kept := names[:0]
		for _, name := range names {
			if !hosted[name] {
				kept = append(kept, name)
			}
		}
		names = kept
	}
	names, ok := composerDropDenied(c, deps, principal, reg, names)
	if !ok {
		return
	}
	if len(names) == 0 {
		c.JSON(http.StatusOK, gin.H{"advisories": gin.H{}})
		return
	}

	apiURL, ok := composerUpstreamAdvisoryURL(c, deps, adapter, reg)
	if !ok {
		return
	}
	if apiURL == "" {
		c.JSON(http.StatusOK, gin.H{"advisories": gin.H{}})
		return
	}

	art := composerMirrorArtifact(reg, composerAdvisoryPath)
	form := url.Values{"packages[]": names}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, strings.NewReader(form.Encode()))
	if err != nil {
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// The api-url can name another host, or plain http on the same one; the
	// registry credential only goes to the registry's own origin.
	call := cache.UpstreamCall{Principal: principal, Artifact: art, Adapter: adapter, Kind: cache.UpstreamMetadata, Throttled: true,
		Anonymous: !sameOriginAsUpstream(req.URL, reg.UpstreamURL)}
	body, err := cache.CallUpstream(ctx, deps.Gateway, call, func(ctx context.Context, cred *registry.Credential) ([]byte, error) {
		req := req.WithContext(ctx)
		if cred != nil {
			registry.ApplyCredential(req, *cred)
		}
		resp, err := adapter.Client.Do(req)
		if err != nil {
			return nil, err
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return nil, registry.NewErrUpstreamStatus(art, resp)
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, composerAdvisoryMaxResponse+1))
		if err != nil {
			return nil, err
		}
		return body, nil
	})
	if err != nil {
		slog.WarnContext(ctx, "composer advisory fetch failed", "err", err)
		handleFetchError(c, deps, art, err)
		return
	}
	if len(body) > composerAdvisoryMaxResponse || !json.Valid(body) {
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}
	c.Data(http.StatusOK, "application/json", body)
}

// sameOriginAsUpstream reports whether u has the upstream URL's scheme and
// host, port included.
func sameOriginAsUpstream(u *url.URL, upstream string) bool {
	base, err := url.Parse(strings.TrimSpace(upstream))
	return err == nil && base.Host != "" && strings.EqualFold(u.Scheme, base.Scheme) && strings.EqualFold(u.Host, base.Host)
}

// composerDropDenied removes the names a mirror of the tenant must refuse. A
// failed lookup answers 502 and reports false.
func composerDropDenied(c *gin.Context, deps Deps, principal auth.Principal, reg registries.Registry, names []string) ([]string, bool) {
	if deps.MirrorDenier == nil || len(names) == 0 {
		return names, true
	}
	ctx := c.Request.Context()
	var denied func(string) bool
	var lookupErr error
	if f, ok := deps.MirrorDenier.(mirrorDenyFilter); ok {
		d, err := f.MirrorDenyFilter(ctx, principal.TenantID, ecosystem.Composer, reg.Addressing)
		if err != nil {
			slog.WarnContext(ctx, "composer advisory deny lookup failed", "err", err)
			c.String(http.StatusBadGateway, "upstream unavailable")
			return nil, false
		}
		denied = d
	} else {
		denied = func(name string) bool {
			den, err := deps.MirrorDenier.MirrorDenied(ctx, principal.TenantID, ecosystem.Composer, name, reg.Addressing)
			if err != nil && lookupErr == nil {
				lookupErr = err
			}
			return den.Denied
		}
	}
	kept := make([]string, 0, len(names))
	for _, name := range names {
		if denied == nil || !denied(name) {
			kept = append(kept, name)
		}
	}
	if lookupErr != nil {
		slog.WarnContext(ctx, "composer advisory deny lookup failed", "err", lookupErr)
		c.String(http.StatusBadGateway, "upstream unavailable")
		return nil, false
	}
	return kept, true
}

// composerUpstreamAdvisoryURL reads the upstream packages.json's
// security-advisories api-url, resolved against the upstream base. ""
// means the upstream advertises none; ok=false means a response was
// already written.
func composerUpstreamAdvisoryURL(c *gin.Context, deps Deps, adapter *composerregistry.Adapter, reg registries.Registry) (apiURL string, ok bool) {
	art := composerMirrorArtifact(reg, "packages.json")
	res, ok := composerMirrorMetadata(c, deps, PrincipalFrom(c), art, adapter)
	if !ok {
		return "", false
	}
	var doc struct {
		SecurityAdvisories struct {
			APIURL string `json:"api-url"`
		} `json:"security-advisories"`
	}
	if err := json.Unmarshal(res.Body, &doc); err != nil {
		c.String(http.StatusBadGateway, "upstream unavailable")
		return "", false
	}
	if doc.SecurityAdvisories.APIURL == "" {
		return "", true
	}
	base, err := url.Parse(strings.TrimSuffix(reg.UpstreamURL, "/") + "/packages.json")
	if err != nil {
		c.String(http.StatusBadGateway, "upstream unavailable")
		return "", false
	}
	resolved, err := base.Parse(doc.SecurityAdvisories.APIURL)
	if err != nil || (resolved.Scheme != "http" && resolved.Scheme != "https") {
		c.String(http.StatusBadGateway, "upstream unavailable")
		return "", false
	}
	return resolved.String(), true
}

func decodeComposerJSON(body []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing data after JSON document")
	}
	return nil
}

func encodeComposerJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// rewriteComposerPackagesRoot points a repo's root packages.json's metadata
// lookup and advisory API at kurra's own routes, and strips what would send
// Composer past kurra: the v1 provider-lookup fields (providers-url,
// provider-includes, providers-lazy-url) that this handler does not implement
// (modern Composer only consults metadata-url), the download mirrors, and the
// download-notification URL (a write to a third party).
func rewriteComposerPackagesRoot(body []byte, registryURL string) ([]byte, error) {
	var doc map[string]any
	if err := decodeComposerJSON(body, &doc); err != nil {
		return nil, err
	}
	if doc == nil {
		return nil, errors.New("packages.json is not an object")
	}

	doc["metadata-url"] = registryURL + "/p2/%package%.json"
	// list, search and providers-api are absolute URLs of the upstream's own
	// endpoints that kurra does not proxy; left in, they would send Composer
	// to the upstream directly.
	for _, key := range []string{
		"providers-url", "provider-includes", "providers-lazy-url", "mirrors", "notify-batch",
		"list", "search", "providers-api", "metadata-changes-url",
	} {
		delete(doc, key)
	}
	// Composer POSTs every required name to api-url.
	if sa, ok := doc["security-advisories"].(map[string]any); ok {
		if _, ok := sa["api-url"]; ok {
			sa["api-url"] = registryURL + "/" + composerAdvisoryPath + "/"
		}
	}
	return encodeComposerJSON(doc)
}

// rewriteComposerP2DistURLs points every version's dist.url at this registry.
// A dist with a usable reference and archive type becomes
// {registry}/dists/{vendor}/{package}/{reference}.{type}, a stable URL that
// carries no secret (Composer records it in composer.lock); any other dist
// becomes {registry}/dist/{vendor}/{package}/{token}, with the real URL in a
// signed token. Per-dist download mirrors are removed. The package name comes
// from the document's packages map, since a minified version list leaves it
// out of every entry after the first. A document of any other shape is an
// error: its dist URLs could not be rewritten, and passing them through would
// send the client past kurra.
func rewriteComposerP2DistURLs(body []byte, registryURL, registryID, tenantID string) ([]byte, error) {
	var doc map[string]any
	if err := decodeComposerJSON(body, &doc); err != nil {
		return nil, err
	}
	switch pkgs := doc["packages"].(type) {
	case map[string]any:
		for key, versions := range pkgs {
			name := strings.ToLower(key)
			if !composerNameRe.MatchString(name) {
				return nil, fmt.Errorf("unexpected package name %q", key)
			}
			var entries []any
			switch v := versions.(type) {
			case []any:
				entries = v
			case map[string]any:
				for _, e := range v {
					entries = append(entries, e)
				}
			default:
				return nil, fmt.Errorf("unexpected versions of %q", key)
			}
			for _, e := range entries {
				version, ok := e.(map[string]any)
				if !ok {
					return nil, fmt.Errorf("unexpected version entry of %q", key)
				}
				if dist, ok := version["dist"].(map[string]any); ok {
					rewriteComposerDist(dist, registryURL, registryID, tenantID, name)
				}
			}
		}
	case []any:
		if len(pkgs) != 0 {
			return nil, errors.New("unexpected packages list")
		}
	default:
		return nil, errors.New("document has no packages")
	}
	return encodeComposerJSON(doc)
}

func rewriteComposerDist(dist map[string]any, registryURL, registryID, tenantID, name string) {
	delete(dist, "mirrors")
	u, _ := dist["url"].(string)
	if u == "" {
		return
	}
	ref, _ := dist["reference"].(string)
	typ, _ := dist["type"].(string)
	if composerRefRe.MatchString(ref) && composerDistTypes[typ] {
		dist["url"] = registryURL + "/dists/" + name + "/" + ref + "." + typ
		return
	}
	dist["url"] = registryURL + "/dist/" + name + "/" + registry.EncodeOpaqueUpstreamURL(composerDistPurpose(registryID, name), u, tenantID)
}

// composerMirrorNamed is the artifact a download of a version of package name
// is judged as: the mirror's, named by the lower-case package name.
func composerMirrorNamed(reg registries.Registry, name string) registry.Artifact {
	art := composerMirrorArtifact(reg, "")
	art.Name = strings.ToLower(name)
	return art
}

// composerDropBlocked leaves out of a provider document the versions the
// governance blocklist blocks, so that no constraint resolves to one. marks
// answers for a package's versions, as listed. A minified document is
// expanded first, as removing an entry would otherwise change the next one's
// fields, and served unminified. A document with nothing blocked is returned
// as it is.
func composerDropBlocked(body []byte, marks func(pkg string, versions []string) func(string) string) ([]byte, error) {
	var doc map[string]any
	if err := decodeComposerJSON(body, &doc); err != nil {
		return nil, err
	}
	pkgs, _ := doc["packages"].(map[string]any)
	_, minified := doc["minified"]
	byPkg := map[string]func(string) string{}
	lists := map[string][]map[string]any{}
	for key, versions := range pkgs {
		var entries []map[string]any
		switch v := versions.(type) {
		case []any:
			for _, e := range v {
				entry, ok := e.(map[string]any)
				if !ok {
					return body, nil
				}
				entries = append(entries, entry)
			}
		case map[string]any:
			for k, e := range v {
				entry, ok := e.(map[string]any)
				if !ok {
					return body, nil
				}
				if _, has := entry["version"]; !has {
					entry = maps.Clone(entry)
					entry["version"] = k
				}
				entries = append(entries, entry)
			}
		default:
			return body, nil
		}
		if minified {
			entries = composerExpandVersions(entries)
		}
		lists[key] = entries
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			if v, _ := e["version"].(string); v != "" {
				names = append(names, v)
			}
		}
		if mark := marks(key, names); mark != nil {
			byPkg[key] = mark
		}
	}
	if len(byPkg) == 0 {
		return body, nil
	}
	for key, entries := range lists {
		kept := make([]any, 0, len(entries))
		for _, e := range entries {
			if v, _ := e["version"].(string); byPkg[key] != nil && v != "" && byPkg[key](v) != "" {
				continue
			}
			kept = append(kept, e)
		}
		pkgs[key] = kept
	}
	delete(doc, "minified")
	return encodeComposerJSON(doc)
}

// composerFindDist finds in a provider document the URL of the dist of name
// with the given reference and type.
func composerFindDist(body []byte, name, ref, typ string) (string, bool) {
	var doc struct {
		Minified string                      `json:"minified"`
		Packages map[string][]map[string]any `json:"packages"`
	}
	if err := decodeComposerJSON(body, &doc); err != nil {
		return "", false
	}
	for key, versions := range doc.Packages {
		if !strings.EqualFold(key, name) {
			continue
		}
		if doc.Minified != "" {
			versions = composerExpandVersions(versions)
		}
		for _, version := range versions {
			dist, _ := version["dist"].(map[string]any)
			u, _ := dist["url"].(string)
			r, _ := dist["reference"].(string)
			t, _ := dist["type"].(string)
			if u != "" && r == ref && t == typ {
				return u, true
			}
		}
	}
	return "", false
}

// composerFindDistVersion finds in a provider document the version of name
// whose dist match accepts. Several versions can share one commit; a release
// is preferred over a branch (dev-main, 1.x-dev), as advisories name releases.
func composerFindDistVersion(body []byte, name string, match func(dist map[string]any) bool) (string, bool) {
	var doc struct {
		Minified string                      `json:"minified"`
		Packages map[string][]map[string]any `json:"packages"`
	}
	if err := decodeComposerJSON(body, &doc); err != nil {
		return "", false
	}
	var branch string
	for key, versions := range doc.Packages {
		if !strings.EqualFold(key, name) {
			continue
		}
		if doc.Minified != "" {
			versions = composerExpandVersions(versions)
		}
		for _, v := range versions {
			dist, _ := v["dist"].(map[string]any)
			version, _ := v["version"].(string)
			if version == "" || dist == nil || !match(dist) {
				continue
			}
			if !strings.HasPrefix(version, "dev-") && !strings.HasSuffix(version, "-dev") {
				return version, true
			}
			if branch == "" {
				branch = version
			}
		}
	}
	return branch, branch != ""
}

// composerExpandVersions undoes Composer's minified version lists: each entry
// after the first holds only the fields that differ from the one before it,
// and "__unset" removes a field.
// https://github.com/composer/composer/blob/main/src/Composer/MetadataMinifier/MetadataMinifier.php
func composerExpandVersions(versions []map[string]any) []map[string]any {
	out := make([]map[string]any, 0, len(versions))
	var prev map[string]any
	for _, delta := range versions {
		cur := make(map[string]any, len(prev)+len(delta))
		maps.Copy(cur, prev)
		for k, v := range delta {
			if s, ok := v.(string); ok && s == "__unset" {
				delete(cur, k)
				continue
			}
			cur[k] = v
		}
		out = append(out, cur)
		prev = cur
	}
	return out
}
