package api

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/fileversion"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	rubygemsreg "github.com/kurra-dev/kurra/internal/registry/rubygems"
)

// maxRubyGemsNameCandidates bounds how many gem names a file name is checked
// against (see rubygemsNameCandidates).
const maxRubyGemsNameCandidates = 8

// RubyGemsVersionsCache keeps the last `versions` document each mirror
// fetched, for a short time, so that serving cached gems can check them
// against upstream yanks without a request to the upstream each time. The
// documents are the same slices the gateway's metadata cache holds.
type RubyGemsVersionsCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	max     int
	entries map[string]rubygemsVersionsEntry
}

type rubygemsVersionsEntry struct {
	body []byte
	at   time.Time
}

// NewRubyGemsVersionsCache returns a cache holding up to max documents (one
// per mirror), each for ttl.
func NewRubyGemsVersionsCache(ttl time.Duration, max int) *RubyGemsVersionsCache {
	return &RubyGemsVersionsCache{ttl: ttl, max: max, entries: map[string]rubygemsVersionsEntry{}}
}

func (c *RubyGemsVersionsCache) get(key string) ([]byte, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok || time.Since(e.at) >= c.ttl {
		delete(c.entries, key)
		return nil, false
	}
	return e.body, true
}

func (c *RubyGemsVersionsCache) put(key string, body []byte) {
	if c == nil || c.max <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.entries[key]; !ok && len(c.entries) >= c.max {
		for k, e := range c.entries {
			if time.Since(e.at) >= c.ttl {
				delete(c.entries, k)
			}
		}
		for k := range c.entries {
			if len(c.entries) < c.max {
				break
			}
			delete(c.entries, k)
		}
	}
	c.entries[key] = rubygemsVersionsEntry{body: body, at: time.Now()}
}

// rubygemsMirrorArtifact is the artifact a mirror fetches through: scoped to
// the registry for the cache key and carrying the registry's own upstream
// credential.
func rubygemsMirrorArtifact(reg registries.Registry, name, path string) registry.Artifact {
	return registry.Artifact{
		Ecosystem:            "rubygems",
		Name:                 name,
		Path:                 path,
		RegistryID:           reg.ID,
		UpstreamCredentialID: reg.UpstreamCredentialID,
	}
}

// rubygemsMirrorAdapter builds the adapter for reg's own upstream.
func rubygemsMirrorAdapter(deps Deps, reg registries.Registry) (*rubygemsreg.Adapter, bool) {
	if strings.TrimSpace(reg.UpstreamURL) == "" {
		return nil, false
	}
	return rubygemsreg.NewForUpstream(reg.UpstreamURL, deps.UpstreamHTTPClient), true
}

// rubygemsMirrorMetadata fetches an index document through the gateway. On
// failure (no response at all, including an unresolvable credential) it has
// answered 502 and returns false.
func rubygemsMirrorMetadata(c *gin.Context, deps Deps, principal auth.Principal, art registry.Artifact, adapter *rubygemsreg.Adapter) (cache.MetadataResponse, bool) {
	res, err := deps.Gateway.FetchMetadataLiveStale(c.Request.Context(), principal, art, adapter)
	if err != nil {
		if errors.Is(err, cache.ErrCredentialUnavailable) {
			logCredentialUnavailable(c, art, err)
			c.String(http.StatusBadGateway, "upstream credential unavailable")
			return res, false
		}
		slog.WarnContext(c.Request.Context(), "rubygems upstream fetch failed", "name", art.Name, "path", art.Path, "err", err)
		c.String(http.StatusBadGateway, "upstream unavailable")
		return res, false
	}
	return res, true
}

// checkRubyGemsMirrorDenied refuses (the denial's status, plain text) a gem
// the tenant's hosted registries reserve or have ever hosted, and reports
// whether the request may continue. It runs before any cache or upstream
// access, so a copy cached earlier, or a stale index document, is not served
// either. A failed lookup refuses too (502). The reason does not say which
// registry or tenant reserved the name.
func checkRubyGemsMirrorDenied(c *gin.Context, deps Deps, principal auth.Principal, reg registries.Registry, name string) bool {
	if deps.MirrorDenier == nil {
		return true
	}
	den, err := deps.MirrorDenier.MirrorDenied(c.Request.Context(), principal.TenantID, ecosystem.RubyGems, name, reg.Addressing)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "rubygems mirror deny lookup failed", "name", name, "err", err)
		c.String(http.StatusBadGateway, "could not check whether this gem name is reserved")
		return false
	}
	if den.Denied {
		writeRefusal(c, registry.Artifact{Ecosystem: string(ecosystem.RubyGems)}, den.Status, reservedNameMessage("gem", name))
		return false
	}
	return true
}

// checkRubyGemsMirrorBlocked runs the governance and advisory blocklist over
// the (name, version) pairs a "{name}-{version}[-{platform}]" file can be. The
// artifact itself has no name (the file name alone does not give one), so the
// cache's own blocklist check sees nothing to match. Like the deny list, every
// candidate name is checked, so a block on the real gem cannot be sidestepped.
// It reports false, having written the refusal, when one is blocked.
func checkRubyGemsMirrorBlocked(c *gin.Context, deps Deps, principal auth.Principal, reg registries.Registry, names []string, base string) bool {
	if deps.Gateway == nil {
		return true
	}
	for _, name := range names {
		art := rubygemsMirrorArtifact(reg, name, base+".gem")
		art.Version, _ = fileversion.RubyGems(name, art.Path)
		if err := deps.Gateway.CheckBlocklist(c.Request.Context(), principal, art); err != nil {
			handleFetchError(c, deps, art, err)
			return false
		}
	}
	return true
}

// rubygemsNameCandidates lists the gem names a "{name}-{version}[-{platform}]"
// string can start with: every prefix that ends before a hyphen followed by a
// digit, since a name can itself contain such a hyphen. At most
// maxRubyGemsNameCandidates are returned; ok is false for more (or none).
func rubygemsNameCandidates(base string) (names []string, ok bool) {
	for i := 1; i+1 < len(base); i++ {
		if base[i] != '-' || base[i+1] < '0' || base[i+1] > '9' {
			continue
		}
		if name := base[:i]; rubygemsreg.ValidName(name) {
			names = append(names, name)
		}
	}
	return names, len(names) > 0 && len(names) <= maxRubyGemsNameCandidates
}

// rubygemsYankedIn reports whether the versions document marks filename (a
// file of the gem name) as yanked: the gem's line lists the version as
// "-VERSION[-PLATFORM]".
func rubygemsYankedIn(versions []byte, name, filename string) bool {
	rest, ok := strings.CutPrefix(filename, name+"-")
	if !ok {
		return false
	}
	rest, ok = strings.CutSuffix(rest, ".gem")
	if !ok || rest == "" {
		return false
	}
	marker := []byte("\n" + name + " ")
	i := bytes.Index(versions, marker)
	if i < 0 {
		return false
	}
	line := versions[i+len(marker):]
	if end := bytes.IndexByte(line, '\n'); end >= 0 {
		line = line[:end]
	}
	list, _, _ := strings.Cut(string(line), " ")
	for _, v := range strings.Split(list, ",") {
		if v == "-"+rest {
			return true
		}
	}
	return false
}

// rubygemsVersionsKey scopes a remembered versions document to one mirror.
func rubygemsVersionsKey(principal auth.Principal, reg registries.Registry) string {
	return principal.TenantID + ":" + reg.ID
}

// rubygemsVersionsSnapshot returns the mirror's current `versions` document,
// from the short-lived memory when it is fresh. An error is a failed fetch;
// a document that is not a 200 is reported as errNoVersionsSnapshot.
func rubygemsVersionsSnapshot(c *gin.Context, deps Deps, principal auth.Principal, reg registries.Registry, adapter *rubygemsreg.Adapter) ([]byte, error) {
	key := rubygemsVersionsKey(principal, reg)
	if body, ok := deps.RubyGemsVersions.get(key); ok {
		return body, nil
	}
	res, err := deps.Gateway.FetchMetadataLiveStale(c.Request.Context(), principal, rubygemsMirrorArtifact(reg, "", "versions"), adapter)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		return nil, errNoVersionsSnapshot
	}
	deps.RubyGemsVersions.put(key, res.Body)
	return res.Body, nil
}

var errNoVersionsSnapshot = errors.New("rubygems: no versions document")

// rubygemsFilterIndex removes the denied gems from a `versions` or `names`
// document: every line after the "---" separator starts with a gem name. It
// answers 502 itself and returns false when the denial cannot be decided or
// the document has no separator.
func rubygemsFilterIndex(c *gin.Context, deps Deps, principal auth.Principal, reg registries.Registry, body []byte) ([]byte, bool) {
	if deps.MirrorDenier == nil {
		return body, true
	}
	ctx := c.Request.Context()
	var denied func(string) bool
	var lookupErr error
	if f, ok := deps.MirrorDenier.(mirrorDenyFilter); ok {
		var err error
		if denied, err = f.MirrorDenyFilter(ctx, principal.TenantID, ecosystem.RubyGems, reg.Addressing); err != nil {
			slog.WarnContext(ctx, "rubygems mirror deny filter failed", "err", err)
			c.String(http.StatusBadGateway, "could not check which gem names are reserved")
			return nil, false
		}
	} else {
		denied = func(name string) bool {
			den, err := deps.MirrorDenier.MirrorDenied(ctx, principal.TenantID, ecosystem.RubyGems, name, reg.Addressing)
			if err != nil {
				lookupErr = err
				return true
			}
			return den.Denied
		}
	}
	if denied == nil {
		return body, true
	}
	out, ok := filterCompactIndex(body, denied)
	if !ok {
		slog.WarnContext(ctx, "rubygems upstream index has no separator, refusing to serve it unfiltered")
		c.String(http.StatusBadGateway, "upstream index not recognised")
		return nil, false
	}
	if lookupErr != nil {
		slog.WarnContext(ctx, "rubygems mirror deny lookup failed", "err", lookupErr)
		c.String(http.StatusBadGateway, "could not check which gem names are reserved")
		return nil, false
	}
	return out, true
}

// filterCompactIndex drops the lines of a compact-index document (after its
// "---" line) whose first space-separated field is a name denied reports
// true for. The input is returned as it is when nothing is dropped. ok is
// false when there is no "---" line.
func filterCompactIndex(body []byte, denied func(name string) bool) (out []byte, ok bool) {
	pos := 0
	for {
		if pos >= len(body) {
			return nil, false
		}
		end := bytes.IndexByte(body[pos:], '\n')
		line := body[pos:]
		next := len(body)
		if end >= 0 {
			line, next = body[pos:pos+end], pos+end+1
		}
		pos = next
		if string(line) == "---" {
			break
		}
	}

	var buf *bytes.Buffer
	for start := pos; start < len(body); {
		next := len(body)
		line := body[start:]
		if end := bytes.IndexByte(line, '\n'); end >= 0 {
			next = start + end + 1
			line = line[:end]
		}
		name := line
		if sp := bytes.IndexByte(line, ' '); sp >= 0 {
			name = line[:sp]
		}
		if len(name) > 0 && denied(string(name)) {
			if buf == nil {
				buf = bytes.NewBuffer(make([]byte, 0, len(body)))
				buf.Write(body[:start])
			}
		} else if buf != nil {
			buf.Write(body[start:next])
		}
		start = next
	}
	if buf == nil {
		return body, true
	}
	return buf.Bytes(), true
}

// serveRubyGemsIndex writes a mirror's compact-index document, filtered or
// not, through ServeCompactIndex: the validators are computed here from the
// exact body served, never taken from the upstream's response.
func serveRubyGemsIndex(c *gin.Context, res cache.MetadataResponse, body []byte) {
	setStaleHeaders(c, res)
	ServeCompactIndex(c, res.ContentType, body)
}

// rubygemsMirrorIndex serves a mirror's `versions` (name "" and kind
// "versions"), `names` or one gem's `info/<name>` document: live-proxied
// through the gateway (credentialed, rate-limited against the upstream's own
// budget, coalesced, served stale when the upstream is down). The global
// documents have the denied gems removed; an info document for a denied gem is
// a 403 before anything is fetched. None of the documents carries a URL, so
// there is nothing to rewrite.
func rubygemsMirrorIndex(c *gin.Context, deps Deps, kind, name string) {
	reg := RegistryFrom(c)
	principal := PrincipalFrom(c)
	path := kind
	if name != "" {
		if !rubygemsreg.ValidName(name) {
			c.String(http.StatusNotFound, "not found")
			return
		}
		path = "info/" + name
		if !checkRubyGemsMirrorDenied(c, deps, principal, reg, name) {
			return
		}
	}
	art := rubygemsMirrorArtifact(reg, name, path)
	if !checkEcosystemEnabled(c, deps, principal, art) {
		return
	}
	if name != "" && !checkReputationGate(c, deps, principal, art) {
		return
	}
	adapter, ok := rubygemsMirrorAdapter(deps, reg)
	if !ok {
		c.String(http.StatusBadGateway, "mirror has no upstream")
		return
	}
	res, ok := rubygemsMirrorMetadata(c, deps, principal, art, adapter)
	if !ok {
		return
	}
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		// The upstream refused kurra's credential; relaying that would tell
		// the client its own token is bad.
		slog.ErrorContext(c.Request.Context(), "rubygems upstream refused the index request", "path", path, "tenant_id", principal.TenantID, "status", res.StatusCode)
		c.String(http.StatusBadGateway, "upstream refused the request")
		return
	default:
		c.Data(res.StatusCode, res.ContentType, res.Body)
		return
	}

	body := res.Body
	if kind == "versions" && name == "" {
		deps.RubyGemsVersions.put(rubygemsVersionsKey(principal, reg), res.Body)
	}
	if name == "" {
		if body, ok = rubygemsFilterIndex(c, deps, principal, reg, body); !ok {
			return
		}
	}
	switch {
	case name != "":
		body = rubygemsHideBlockedInfo(body, rubygemsMirrorBlocks(c, deps, principal), name)
	case kind == "versions":
		body = rubygemsMarkBlockedVersions(c.Request.Context(), deps, principal, reg, adapter, rubygemsMirrorBlocks(c, deps, principal), body)
	}
	serveRubyGemsIndex(c, res, body)
}

// rubygemsMirrorChecksum finds the gem a .gem file is of and the compact-index
// checksum it must hash to ("" when there is nothing to verify against). The
// gem's name is not derivable from filename (hyphens), so each candidate name
// is tried against its live info document until a line lists the file; name
// is "" when none does. ok is false when an index fetch fails outright:
// unverifiable bytes are refused, not cached; the response has been written.
func rubygemsMirrorChecksum(c *gin.Context, deps Deps, principal auth.Principal, reg registries.Registry, adapter *rubygemsreg.Adapter, names []string, filename string) (name, checksum string, ok bool) {
	ctx := c.Request.Context()
	for _, name := range names {
		res, err := deps.Gateway.FetchMetadataLiveStale(ctx, principal, rubygemsMirrorArtifact(reg, name, "info/"+name), adapter)
		if err != nil {
			if errors.Is(err, cache.ErrCredentialUnavailable) {
				logCredentialUnavailable(c, rubygemsMirrorArtifact(reg, name, "info/"+name), err)
				c.String(http.StatusBadGateway, "upstream credential unavailable")
				return "", "", false
			}
			slog.WarnContext(ctx, "rubygems info fetch for checksum failed", "name", name, "err", err)
			c.String(http.StatusBadGateway, "upstream unavailable")
			return "", "", false
		}
		if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusNotFound {
			slog.WarnContext(ctx, "rubygems info fetch for checksum failed", "name", name, "status", res.StatusCode)
			c.String(http.StatusBadGateway, "upstream unavailable")
			return "", "", false
		}
		if res.StatusCode == http.StatusOK {
			if sum, listed := rubygemsInfoLine(res.Body, name, filename); listed {
				return name, sum, true
			}
		}
	}
	return "", "", true
}

// serveRubyGemsMirrorGem serves a .gem through the cache. A gem that is not
// cached yet is stored only if its sha256 is the checksum in the compact
// index. A cached gem the upstream has since yanked is a 404, as it is
// upstream. The file name is checked against the deny list under every gem
// name it can belong to, so a reserved name cannot be fetched through another
// name's path.
//
// The artifact is given the gem's name before the cache runs its checks, since
// the minimum age, reputation and the other name-keyed checks judge a file by
// its package. A file name that only one gem name can start a file name with
// gives it; otherwise the compact index says which gem lists the file, and a
// file no gem lists is refused rather than judged under a guess.
func serveRubyGemsMirrorGem(c *gin.Context, deps Deps, filename string) {
	reg := RegistryFrom(c)
	principal := PrincipalFrom(c)
	base, isGem := strings.CutSuffix(filename, ".gem")
	names, ok := rubygemsNameCandidates(base)
	if !isGem || !rubygemsreg.ValidFilename(filename) || !ok {
		c.String(http.StatusNotFound, "not found")
		return
	}
	for _, name := range names {
		if !checkRubyGemsMirrorDenied(c, deps, principal, reg, name) {
			return
		}
	}
	adapter, ok := rubygemsMirrorAdapter(deps, reg)
	if !ok {
		c.String(http.StatusBadGateway, "mirror has no upstream")
		return
	}

	art := rubygemsMirrorArtifact(reg, "", filename)
	// The object lives under the registry's own prefix, so removing the
	// registry removes it.
	art.StorageKey = registries.MirrorPrefix(reg) + art.CacheKey()
	if !checkEcosystemEnabled(c, deps, principal, art) || !checkRubyGemsMirrorBlocked(c, deps, principal, reg, names, base) {
		return
	}

	// A hit is served as-is, unless upstream has yanked it; a storage error
	// surfaces in the fetch.
	cached, err := deps.Gateway.ExistsDirect(c.Request.Context(), principal, art)
	switch {
	case err != nil:
	case cached:
		if yanked, ok := rubygemsCachedYanked(c, deps, principal, reg, adapter, names, filename); !ok {
			return
		} else if yanked {
			c.String(http.StatusNotFound, "not found")
			return
		}
		if len(names) > 1 {
			name, _, ok := rubygemsMirrorChecksum(c, deps, principal, reg, adapter, names, filename)
			if !ok {
				return
			}
			art.Name = name
		}
	default:
		// Learning the checksum reads the upstream; a gem refused by its name
		// must not cost that. With several possible names the real one is not
		// known until the upstream answers.
		if len(names) == 1 {
			named := art
			named.Name = names[0]
			if !checkReputationGate(c, deps, principal, named) {
				return
			}
		}
		name, checksum, ok := rubygemsMirrorChecksum(c, deps, principal, reg, adapter, names, filename)
		if !ok {
			return
		}
		art.ExpectedSHA256 = checksum
		art.Name = name
	}
	if art.Name == "" {
		switch {
		case len(names) == 1:
			art.Name = names[0]
		case err == nil:
			c.String(http.StatusNotFound, "not found")
			return
		}
	}
	serveArtifactWithAdapter(c, deps, art, adapter, registries.RouteArtifact, http.StatusNotFound, http.StatusGone)
}

// rubygemsCachedYanked reports whether the upstream's current versions
// document marks the cached filename yanked. Not knowing (the upstream is
// unreachable or answers something else) is not yanked: the cached copy is
// served. ok is false when the mirror's credential cannot be resolved; the
// 502 has been written.
func rubygemsCachedYanked(c *gin.Context, deps Deps, principal auth.Principal, reg registries.Registry, adapter *rubygemsreg.Adapter, names []string, filename string) (yanked, ok bool) {
	versions, err := rubygemsVersionsSnapshot(c, deps, principal, reg, adapter)
	if err != nil {
		if errors.Is(err, cache.ErrCredentialUnavailable) {
			logCredentialUnavailable(c, rubygemsMirrorArtifact(reg, "", "versions"), err)
			c.String(http.StatusBadGateway, "upstream credential unavailable")
			return false, false
		}
		slog.WarnContext(c.Request.Context(), "rubygems yank check skipped", "err", err)
		return false, true
	}
	for _, name := range names {
		if rubygemsYankedIn(versions, name, filename) {
			return true, true
		}
	}
	return false, true
}
