package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	rpmregistry "github.com/kurra-dev/kurra/internal/registry/rpm"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// rpmHashedRepodata matches a repodata/ file named by the sha256 of its own
// bytes, which is what createrepo's default (unique metadata file names)
// produces. Only such a file is immutable and verifiable.
var rpmHashedRepodata = regexp.MustCompile(`^repodata/([0-9a-f]{64})-[A-Za-z0-9._+-]+$`)

// rpmIsPackageFile reports whether a repository-relative path is a package: a
// binary or source rpm, or a delta rpm a client applies to one it has.
func rpmIsPackageFile(path string) bool {
	return strings.HasSuffix(path, ".rpm") || strings.HasSuffix(path, ".drpm")
}

// rpmIsRepodataFile reports whether path is a file directly under repodata/.
func rpmIsRepodataFile(path string) bool {
	rest, ok := strings.CutPrefix(path, "repodata/")
	return ok && rest != "" && !strings.Contains(rest, "/")
}

// serveRPMMirror serves rest, the path after the slug, from the mirror reg.
//
//   - repomd.xml, its signature and key, and every repodata/ file without a
//     checksum in its name are live-proxied (served stale when the upstream is
//     down, never cached for good);
//   - a repodata/ file named by its sha256 is cached under the registry's own
//     prefix after its bytes hash to that name;
//   - a package file is checked against the deny list, then cached under the
//     registry's own prefix.
func serveRPMMirror(c *gin.Context, deps Deps, reg registries.Registry, rest string) {
	if strings.TrimSpace(reg.UpstreamURL) == "" {
		c.String(http.StatusBadGateway, "mirror has no upstream")
		return
	}
	if !rpmregistry.ValidPath(rest) {
		c.String(http.StatusBadRequest, "invalid rpm path")
		return
	}
	adapter := rpmregistry.NewForUpstream(reg.UpstreamURL, deps.UpstreamHTTPClient)
	adapter.Keys = mirrorKeyProvider(deps, reg)

	switch {
	case rpmIsRepomd(rest):
		rpmMirrorMetadata(c, deps, adapter, rpmMirrorArtifact(reg, "", "", rest))
	case rpmIsRepodataFile(rest):
		art := rpmMirrorArtifact(reg, "", "", rest)
		m := rpmHashedRepodata.FindStringSubmatch(rest)
		if m == nil {
			rpmMirrorMetadata(c, deps, adapter, art)
			return
		}
		if rpmRefuseHead(c) {
			return
		}
		art.ExpectedSHA256 = m[1]
		serveArtifactWithAdapter(c, deps, art, adapter, registries.RouteMetadata, http.StatusNotFound, http.StatusGone)
	case rpmIsPackageFile(rest):
		if rpmRefuseHead(c) {
			return
		}
		serveRPMMirrorPackage(c, deps, reg, adapter, rest)
	default:
		c.String(http.StatusNotFound, "unknown rpm route")
	}
}

// rpmRefuseHead answers a HEAD for a file the mirror caches with a 405,
// because answering it would mean fetching the file into the cache. It
// reports whether it did. Clients download with GET (dnf sends no HEAD), and
// the mirror ignores Range for these files, which HTTP allows: the whole file
// is sent with a 200.
func rpmRefuseHead(c *gin.Context) bool {
	if c.Request.Method != http.MethodHead {
		return false
	}
	c.Header("Allow", "GET")
	c.String(http.StatusMethodNotAllowed, "a mirror serves package and checksum-named metadata files to GET requests only")
	return true
}

// rpmMirrorMetadata live-proxies a mutable repodata/ file through the
// gateway: credentialed with the registry's own upstream credential,
// rate-limited against the upstream's own budget, coalesced, and served stale
// when the upstream fails or throttles. The bytes are relayed exactly as sent:
// repomd.xml carries a signature and names the checksums of the other files,
// so a client verifies them itself.
func rpmMirrorMetadata(c *gin.Context, deps Deps, adapter registry.Adapter, art registry.Artifact) {
	principal := PrincipalFrom(c)
	if !checkEcosystemEnabled(c, deps, principal, art) || !checkReputationGate(c, deps, principal, art) {
		return
	}
	res, err := deps.Gateway.FetchMetadataLiveThrottled(c.Request.Context(), principal, art, adapter)
	if err != nil {
		rpmMetadataFailed(c, art, err)
		return
	}
	switch res.StatusCode {
	case http.StatusOK:
		setStaleHeaders(c, res)
		ct := res.ContentType
		if ct == "" {
			ct = "application/octet-stream"
		}
		// An ETag of the bytes lets a client revalidate with If-None-Match and
		// a 304; Range and HEAD are answered from the fetched copy.
		c.Header("Cache-Control", "private, no-cache")
		sum := sha256.Sum256(res.Body)
		serveBuffered(c, ct, responseValidators{ETag: `"` + hex.EncodeToString(sum[:]) + `"`}, res.Body)
	case http.StatusNotFound, http.StatusGone:
		c.String(res.StatusCode, "not found")
	case http.StatusUnauthorized, http.StatusForbidden:
		// kurra's own credential was refused: relaying it would tell the
		// client its own token is bad.
		slog.ErrorContext(c.Request.Context(), "rpm upstream refused the request",
			"path", art.Path, "tenant_id", principal.TenantID, "status", res.StatusCode)
		c.String(http.StatusBadGateway, "upstream refused the request")
	default:
		slog.WarnContext(c.Request.Context(), "rpm upstream answered unexpectedly", "path", art.Path, "status", res.StatusCode)
		c.String(http.StatusBadGateway, "upstream unavailable")
	}
}

// rpmMetadataFailed answers a metadata fetch that produced no response: a
// credential that cannot be resolved is a 502 before any request is made, an
// upstream that is throttling is its 429 or 503 with Retry-After, anything
// else a 502.
func rpmMetadataFailed(c *gin.Context, art registry.Artifact, err error) {
	var backoff *cache.ErrUpstreamBackoff
	var upstream *registry.ErrUpstreamStatus
	switch {
	case errors.Is(err, cache.ErrCredentialUnavailable):
		logCredentialUnavailable(c, art, err)
		c.String(http.StatusBadGateway, "upstream credential unavailable")
	case errors.As(err, &backoff):
		writeUpstreamThrottled(c, backoff.StatusCode, backoff.RetryAfter)
	case errors.As(err, &upstream) && (upstream.StatusCode == http.StatusTooManyRequests || upstream.StatusCode == http.StatusServiceUnavailable):
		writeUpstreamThrottled(c, upstream.StatusCode, upstream.RetryAfter)
	default:
		slog.WarnContext(c.Request.Context(), "rpm metadata fetch failed", "path", art.Path, "err", err)
		c.String(http.StatusBadGateway, "upstream unavailable")
	}
}

// serveRPMMirrorPackage refuses a package a hosted registry's names cover,
// then serves it through the cache. Upstream 404 and 410 are relayed as
// themselves.
func serveRPMMirrorPackage(c *gin.Context, deps Deps, reg registries.Registry, adapter *rpmregistry.Adapter, rest string) {
	principal := PrincipalFrom(c)
	if !checkRPMMirrorDenied(c, deps, principal, reg, adapter, rest) {
		return
	}
	name, version, _ := rpmParsePackageFilename(rest)
	serveArtifactWithAdapter(c, deps, rpmMirrorArtifact(reg, name, version, rest), adapter, registries.RouteArtifact, http.StatusNotFound, http.StatusGone)
}

// rpmFilenameNames returns the package names a file name can stand for: the
// name an rpm's file name carries, or for anything that does not parse as
// name-version-release.arch.rpm (a delta rpm) every prefix that ends at a
// dash, so no way of writing the file name hides a reserved name.
func rpmFilenameNames(path string) []string {
	if !strings.HasSuffix(path, ".drpm") {
		if name, _, ok := rpmParsePackageFilename(path); ok {
			return []string{name}
		}
	}
	file := path[strings.LastIndex(path, "/")+1:]
	var names []string
	for i := 1; i < len(file); i++ {
		if file[i] == '-' {
			names = append(names, file[:i])
		}
	}
	return names
}

// rpmDeniedMessage is the reason a denied package is refused with. It does not
// say which registry or tenant reserved the name.
var rpmDeniedMessage = reservedMessage("this package, or a name it provides or replaces,")

// checkRPMMirrorDenied refuses a package the organisation's hosted registries
// reserve or the tenant has ever hosted, and reports whether the request may
// continue. A package is refused when its file name's package name is denied,
// or when the repository's own package listing says the file is, provides or
// obsoletes a denied name (dnf installs a package that provides a name, and
// prefers one that obsoletes it). It runs before any cache or package
// access, so a copy cached earlier is not served either. A failed lookup
// refuses too (502). The repository metadata itself is never filtered: its
// signature covers the exact bytes, so a client that has the listing still
// gets a 403 for the file and dnf aborts the transaction; a client-side
// repository priority is the defence that keeps it from asking at all.
func checkRPMMirrorDenied(c *gin.Context, deps Deps, principal auth.Principal, reg registries.Registry, adapter *rpmregistry.Adapter, path string) bool {
	if deps.MirrorDenier == nil {
		return true
	}
	ctx := c.Request.Context()
	for _, name := range rpmFilenameNames(path) {
		den, err := deps.MirrorDenier.MirrorDenied(ctx, principal.TenantID, ecosystem.RPM, name, reg.Addressing)
		if err != nil {
			slog.WarnContext(ctx, "rpm mirror deny lookup failed", "name", name, "err", err)
			c.String(http.StatusBadGateway, "could not check whether this package name is reserved")
			return false
		}
		if den.Denied {
			writeRefusal(c, registry.Artifact{Ecosystem: string(ecosystem.RPM)}, den.Status, rpmDeniedMessage)
			return false
		}
	}
	if strings.HasSuffix(path, ".drpm") {
		return true
	}
	locations, err := rpmDenyIndex.deniedLocations(c, deps, principal, reg, adapter)
	if err != nil {
		slog.WarnContext(ctx, "rpm mirror package listing check failed", "registry_id", reg.ID, "err", err)
		c.String(http.StatusBadGateway, "could not check whether this package is reserved")
		return false
	}
	if _, denied := locations[path]; denied {
		writeRefusal(c, registry.Artifact{Ecosystem: string(ecosystem.RPM)}, reservations.DeniedStatus(ecosystem.RPM), rpmDeniedMessage)
		return false
	}
	return true
}

// rpmDenyTTL is how long the denied-file set computed from a repository's
// package listing is reused. A reservation made meanwhile takes effect for
// files whose names only the listing shows (provides and obsoletes) within
// this time; a file's own name is checked on every request.
const rpmDenyTTL = 30 * time.Second

// rpmDenyMaxEntries bounds the sets kept; the oldest is dropped first.
const rpmDenyMaxEntries = 64

type rpmDenyEntry struct {
	at        time.Time
	locations map[string]struct{}
}

type rpmDeniedIndex struct {
	mu      sync.Mutex
	entries map[string]rpmDenyEntry
	builds  map[string]*sync.Mutex
}

var rpmDenyIndex = &rpmDeniedIndex{entries: map[string]rpmDenyEntry{}, builds: map[string]*sync.Mutex{}}

func (x *rpmDeniedIndex) get(key string) (map[string]struct{}, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	e, ok := x.entries[key]
	if !ok || time.Since(e.at) > rpmDenyTTL {
		return nil, false
	}
	return e.locations, true
}

func (x *rpmDeniedIndex) put(key string, locations map[string]struct{}) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if len(x.entries) >= rpmDenyMaxEntries {
		oldest, first := "", true
		var at time.Time
		for k, e := range x.entries {
			if first || e.at.Before(at) {
				oldest, at, first = k, e.at, false
			}
		}
		delete(x.entries, oldest)
	}
	x.entries[key] = rpmDenyEntry{at: time.Now(), locations: locations}
}

func (x *rpmDeniedIndex) buildLock(key string) *sync.Mutex {
	x.mu.Lock()
	defer x.mu.Unlock()
	m, ok := x.builds[key]
	if !ok {
		m = &sync.Mutex{}
		x.builds[key] = m
	}
	return m
}

// deniedLocations returns the repository-relative paths, among those the
// registry's current package listing names, that a hosted registry's names
// cover. A nil set means nothing is denied. Concurrent callers for one
// registry share one build.
func (x *rpmDeniedIndex) deniedLocations(c *gin.Context, deps Deps, principal auth.Principal, reg registries.Registry, adapter *rpmregistry.Adapter) (map[string]struct{}, error) {
	key := principal.TenantID + "|" + reg.ID
	if set, ok := x.get(key); ok {
		return set, nil
	}
	lock := x.buildLock(key)
	lock.Lock()
	defer lock.Unlock()
	if set, ok := x.get(key); ok {
		return set, nil
	}
	set, err := rpmBuildDeniedLocations(c, deps, principal, reg, adapter)
	if err != nil {
		return nil, err
	}
	x.put(key, set)
	return set, nil
}

// rpmDenyPredicate returns the tenant's name predicate, nil when no name is
// denied, and a function reporting the first lookup that failed while the
// predicate ran. A denier that can decide a whole list at once is asked once
// and cannot fail later; others are asked per distinct name.
func rpmDenyPredicate(ctx context.Context, deps Deps, principal auth.Principal, reg registries.Registry) (denied func(string) bool, failed func() error, err error) {
	if f, ok := deps.MirrorDenier.(mirrorDenyFilter); ok {
		denied, err = f.MirrorDenyFilter(ctx, principal.TenantID, ecosystem.RPM, reg.Addressing)
		return denied, func() error { return nil }, err
	}
	seen := map[string]bool{}
	var firstErr error
	return func(name string) bool {
			if d, ok := seen[name]; ok {
				return d
			}
			den, err := deps.MirrorDenier.MirrorDenied(ctx, principal.TenantID, ecosystem.RPM, name, reg.Addressing)
			if err != nil && firstErr == nil {
				firstErr = err
			}
			seen[name] = den.Denied
			return den.Denied
		},
		func() error { return firstErr }, nil
}

func rpmBuildDeniedLocations(c *gin.Context, deps Deps, principal auth.Principal, reg registries.Registry, adapter *rpmregistry.Adapter) (map[string]struct{}, error) {
	ctx := c.Request.Context()
	denied, failed, err := rpmDenyPredicate(ctx, deps, principal, reg)
	if err != nil {
		return nil, err
	}
	if denied == nil {
		return nil, nil
	}

	repomdArt := rpmMirrorArtifact(reg, "", "", "repodata/repomd.xml")
	res, err := deps.Gateway.FetchMetadataLiveThrottled(ctx, principal, repomdArt, adapter)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("repomd.xml answered %d", res.StatusCode)
	}
	primaryPath, err := rpmregistry.PrimaryLocation(res.Body)
	if err != nil {
		return nil, err
	}

	primaryArt := rpmMirrorArtifact(reg, "", "", primaryPath)
	var raw io.ReadCloser
	if m := rpmHashedRepodata.FindStringSubmatch(primaryPath); m != nil {
		primaryArt.ExpectedSHA256 = m[1]
		raw, _, err = deps.Gateway.FetchWithAdapterAndMode(ctx, principal, primaryArt, adapter)
		if err != nil {
			return nil, err
		}
	} else {
		live, err := deps.Gateway.FetchMetadataLiveThrottled(ctx, principal, primaryArt, adapter)
		if err != nil {
			return nil, err
		}
		if live.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("primary metadata answered %d", live.StatusCode)
		}
		raw = io.NopCloser(bytes.NewReader(live.Body))
	}
	defer func() { _ = raw.Close() }()

	plain, err := rpmregistry.OpenMetadata(raw, primaryPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = plain.Close() }()

	var set map[string]struct{}
	err = rpmregistry.ParsePrimary(plain, func(p rpmregistry.PrimaryPackage) {
		for _, name := range p.Names() {
			if denied(name) {
				if set == nil {
					set = map[string]struct{}{}
				}
				set[p.Location] = struct{}{}
				return
			}
		}
	})
	if err != nil {
		return nil, err
	}
	if err := failed(); err != nil {
		return nil, err
	}
	return set, nil
}
