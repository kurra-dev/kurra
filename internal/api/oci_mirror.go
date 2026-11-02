package api

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	ociregistry "github.com/kurra-dev/kurra/internal/registry/oci"
)

// ociKindReferrers is GET /v2/<repo>/referrers/<digest>. It is not an OCIKind
// of the shared parser: the Helm upstream mirrors that share that parser
// serve no referrers.
const ociKindReferrers OCIKind = 1000

// ociParseReferrers splits "<repo>/referrers/<digest>". The digest is checked
// by the caller.
func ociParseReferrers(path string) (repo, digest string, ok bool) {
	repo, digest, found := ociCutLastSegment(path, "/referrers/")
	if !found || repo == "" || digest == "" || strings.Contains(digest, "/") {
		return "", "", false
	}
	return repo, digest, true
}

// ociMirrorDenied refuses a repository that a reservation of the tenant's
// organisation covers and reports whether it did. Docker and Helm registries
// are reached by their own host, so a name that was once published to a
// hosted registry of the tenant is not refused here: only an explicit
// reservation is. A Docker reservation covers repository paths; a Helm one
// covers the chart name, which is the last segment of the repository path, so
// a reserved chart is refused under any path prefix. A failed lookup refuses
// too (502), rather than serve a name that may be reserved. The answer does
// not say which registry or tenant reserved it.
func ociMirrorDenied(c *gin.Context, deps Deps, m ociMirror, repo string) bool {
	if deps.MirrorDenier == nil || m.RegistryID == "" {
		return false
	}
	eco := ecosystem.Docker
	name, noun := repo, "repository"
	switch m.Ecosystem {
	case ecosystem.Docker:
	case ecosystem.Helm:
		eco, name, noun = ecosystem.Helm, repo[strings.LastIndex(repo, "/")+1:], "chart"
	default:
		return false
	}
	den, err := deps.MirrorDenier.MirrorDenied(c.Request.Context(), PrincipalFrom(c).TenantID, eco, name, registries.AddressingHostname)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "oci mirror deny lookup failed", "name", repo, "err", err)
		ociError(c, http.StatusBadGateway, "UNAVAILABLE", "could not check whether this "+noun+" is reserved")
		return true
	}
	if den.Denied {
		ociError(c, den.Status, "DENIED", reservedMessage(fmt.Sprintf("%s %q", noun, name)))
		return true
	}
	return false
}

// ociTagsPath is the upstream path of a tag listing: the client's n and last,
// validated and forwarded, nothing else. n=0 is answered here with an empty
// list and no Link, as the distribution spec says, and reports false.
func ociTagsPath(c *gin.Context, repo string) (string, bool) {
	q := c.Request.URL.Query()
	forward := url.Values{}
	if q.Has("n") {
		n, err := strconv.Atoi(q.Get("n"))
		if err != nil || n < 0 {
			ociError(c, http.StatusBadRequest, "PAGINATION_NUMBER_INVALID", "n must be a non-negative integer")
			return "", false
		}
		if n == 0 {
			c.AbortWithStatusJSON(http.StatusOK, gin.H{"name": repo, "tags": []string{}})
			return "", false
		}
		forward.Set("n", strconv.Itoa(n))
	}
	if last := q.Get("last"); last != "" {
		if !OCIValidTag(last) {
			ociError(c, http.StatusBadRequest, "TAG_INVALID", "last is not a valid tag")
			return "", false
		}
		forward.Set("last", last)
	}
	if len(forward) == 0 {
		return "tags/list", true
	}
	return "tags/list?" + forward.Encode(), true
}

// ociArtifactTypePattern is an RFC 6838 media type, which is what a referrers
// artifactType filter holds.
var ociArtifactTypePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9!#$&^_.+-]{0,126}/[A-Za-z0-9][A-Za-z0-9!#$&^_.+-]{0,126}$`)

// ociReferrersPath is the upstream path of a referrers listing, with the
// artifactType filter and the paging parameters forwarded when valid.
func ociReferrersPath(c *gin.Context, digest string) (string, bool) {
	if !ociDigestPattern.MatchString(digest) {
		ociError(c, http.StatusBadRequest, "DIGEST_INVALID", "invalid digest")
		return "", false
	}
	q := c.Request.URL.Query()
	forward := url.Values{}
	if t := q.Get("artifactType"); t != "" {
		if !ociArtifactTypePattern.MatchString(t) {
			ociError(c, http.StatusBadRequest, "UNSUPPORTED", "artifactType is not a media type")
			return "", false
		}
		forward.Set("artifactType", t)
	}
	for _, key := range []string{"n", "last"} {
		if v := q.Get(key); v != "" {
			if key == "n" {
				if n, err := strconv.Atoi(v); err != nil || n <= 0 {
					ociError(c, http.StatusBadRequest, "PAGINATION_NUMBER_INVALID", "n must be a positive integer")
					return "", false
				}
			} else if !ociDigestPattern.MatchString(v) {
				ociError(c, http.StatusBadRequest, "DIGEST_INVALID", "last is not a digest")
				return "", false
			}
			forward.Set(key, v)
		}
	}
	path := "referrers/" + digest
	if len(forward) > 0 {
		path += "?" + forward.Encode()
	}
	return path, true
}

// ociRewriteLink makes an upstream pagination Link point back at kurra: the
// path and the paging parameters only, never the upstream's host or any other
// parameter. An empty result means the Link is not forwarded.
func ociRewriteLink(link string) string {
	start, end := strings.Index(link, "<"), strings.Index(link, ">")
	if start != 0 || end < 2 {
		return ""
	}
	u, err := url.Parse(link[1:end])
	if err != nil || !strings.HasPrefix(u.Path, "/v2/") {
		return ""
	}
	keep := url.Values{}
	for _, key := range []string{"n", "last", "artifactType"} {
		if v := u.Query().Get(key); v != "" {
			keep.Set(key, v)
		}
	}
	target := u.EscapedPath()
	if len(keep) > 0 {
		target += "?" + keep.Encode()
	}
	return "<" + target + `>; rel="next"`
}

// ociNotFoundCode is the distribution-spec error code for a missing path.
func ociNotFoundCode(path string) string {
	switch {
	case strings.HasPrefix(path, "blobs/"):
		return "BLOB_UNKNOWN"
	case strings.HasPrefix(path, "manifests/"):
		return "MANIFEST_UNKNOWN"
	}
	return "NAME_UNKNOWN"
}

// ociThrottled answers a pull the upstream's limit stopped: 429
// TOOMANYREQUESTS with Retry-After, whether kurra knew the limit was spent
// (a recorded quota or backoff window) or the upstream just said so. status
// 503 from the upstream stays a 503.
func ociThrottled(c *gin.Context, status int, retryAfter time.Duration) {
	secs := max(int((retryAfter+time.Second-1)/time.Second), 1)
	c.Header("Retry-After", strconv.Itoa(secs))
	code, message := "TOOMANYREQUESTS", "the upstream registry is rate limiting this mirror; retry later"
	if status == http.StatusServiceUnavailable {
		code, message = "UNAVAILABLE", "the upstream registry is unavailable; retry later"
	}
	if m, ok := ociMirrorFrom(c); ok && m.anonymousHub() && status != http.StatusServiceUnavailable {
		message = "the Docker Hub limit for anonymous pulls is used up; add a Docker Hub credential to this mirror, or retry later"
	}
	ociError(c, status, code, message)
}

// ociQuotaRefused answers a pull refused by the upstream quota kurra counts:
// spent, or, on an anonymous egress, this tenant's fair share of it used while
// what is left is owed to others.
func ociQuotaRefused(c *gin.Context, quotaErr *cache.ErrUpstreamQuotaExhausted) {
	if !quotaErr.Share {
		ociThrottled(c, http.StatusTooManyRequests, time.Until(quotaErr.Quota.ResetAt))
		return
	}
	secs := max(int((time.Until(quotaErr.Quota.ResetAt)+time.Second-1)/time.Second), 1)
	c.Header("Retry-After", strconv.Itoa(secs))
	upstream := "an upstream"
	if m, ok := ociMirrorFrom(c); ok && m.anonymousHub() {
		upstream = "a Docker Hub"
	}
	ociError(c, http.StatusTooManyRequests, "TOOMANYREQUESTS",
		"this tenant has used its share of the limit for anonymous pulls that every tenant of this upstream shares; add "+upstream+" credential to this mirror, or retry later")
}

// ociFetchError answers a failed fetch from the upstream in the distribution
// spec's error shape. It never relays anything of the upstream's answer but
// its status: an upstream 401 or 403 is kurra's own credential being refused
// and is a 403 DENIED, with no WWW-Authenticate, because a client that sees
// the upstream's challenge sends its kurra credentials to the upstream's
// realm.
func ociFetchError(c *gin.Context, deps Deps, art registry.Artifact, err error) {
	var quotaErr *cache.ErrUpstreamQuotaExhausted
	var backoff *cache.ErrUpstreamBackoff
	var upstreamErr *registry.ErrUpstreamStatus
	switch {
	case errors.Is(err, cache.ErrFillStopped) && c.Request.Context().Err() == nil:
		// Not the upstream's: this replica is shutting down.
		slog.WarnContext(c.Request.Context(), "artifact fetch stopped by shutdown", "ecosystem", art.Ecosystem, "name", art.Name, "upstream_id", art.UpstreamID)
		c.Header("Retry-After", strconv.Itoa(fillStoppedRetryAfter))
		ociError(c, http.StatusServiceUnavailable, "UNAVAILABLE", "this server is shutting down; retry")
	case (errors.Is(err, cache.ErrSpoolFull) || errors.Is(err, cache.ErrStorageWrite)) && c.Request.Context().Err() == nil:
		// Not the upstream's: nothing was stored, and a retry may succeed.
		slog.WarnContext(c.Request.Context(), "artifact fetch failed before it was stored", "ecosystem", art.Ecosystem, "name", art.Name, "upstream_id", art.UpstreamID, "err", err)
		c.Header("Retry-After", fillRetryAfterHeader())
		ociError(c, http.StatusServiceUnavailable, "UNAVAILABLE", "the blob could not be stored right now; retry")
	case errors.As(err, &quotaErr):
		slog.WarnContext(c.Request.Context(), "upstream quota exhausted", "ecosystem", art.Ecosystem, "name", art.Name, "resetAt", quotaErr.Quota.ResetAt, "share", quotaErr.Share)
		ociQuotaRefused(c, quotaErr)
	case errors.As(err, &backoff):
		slog.WarnContext(c.Request.Context(), "upstream backing off, not contacted", "ecosystem", art.Ecosystem, "name", art.Name, "status_code", backoff.StatusCode)
		ociThrottled(c, backoff.StatusCode, backoff.RetryAfter)
	case errors.As(err, &upstreamErr) && (upstreamErr.StatusCode == http.StatusTooManyRequests || upstreamErr.StatusCode == http.StatusServiceUnavailable):
		slog.WarnContext(c.Request.Context(), "upstream throttled fetch", "ecosystem", art.Ecosystem, "name", art.Name, "status_code", upstreamErr.StatusCode, "retry_after", upstreamErr.RetryAfter)
		ociThrottled(c, upstreamErr.StatusCode, upstreamErr.RetryAfter)
	case errors.As(err, &upstreamErr) && upstreamErr.StatusCode == http.StatusNotFound:
		ociError(c, http.StatusNotFound, ociNotFoundCode(art.Path), "not found")
	case errors.As(err, &upstreamErr) && (upstreamErr.StatusCode == http.StatusUnauthorized || upstreamErr.StatusCode == http.StatusForbidden):
		slog.ErrorContext(c.Request.Context(), "oci upstream refused the request: likely a bad upstream credential",
			"name", art.Name, "tenant_id", PrincipalFrom(c).TenantID, "upstream_id", art.UpstreamID, "status_code", upstreamErr.StatusCode)
		recordFetchHealthFailure(c, deps, PrincipalFrom(c), art, err)
		ociError(c, http.StatusForbidden, "DENIED", "upstream registry denied access; check this mirror's upstream credential")
	case errors.Is(err, ociregistry.ErrDigestMismatch) || errors.Is(err, cache.ErrIntegrity):
		slog.ErrorContext(c.Request.Context(), "oci upstream bytes do not match their digest, refused",
			"name", art.Name, "path", art.Path, "tenant_id", PrincipalFrom(c).TenantID, "upstream_id", art.UpstreamID, "err", err)
		recordFetchHealthFailure(c, deps, PrincipalFrom(c), art, err)
		ociError(c, http.StatusBadGateway, "DIGEST_INVALID", "the upstream registry sent bytes that do not match their digest")
	case errors.Is(err, cache.ErrCredentialUnavailable):
		logCredentialUnavailable(c, art, err)
		ociError(c, http.StatusBadGateway, "UNAVAILABLE", "upstream credential unavailable")
	case errors.Is(err, registry.ErrTooLarge):
		slog.WarnContext(c.Request.Context(), "oci upstream answer too large", "name", art.Name, "path", art.Path, "err", err)
		recordFetchHealthFailure(c, deps, PrincipalFrom(c), art, err)
		ociError(c, http.StatusBadGateway, "UNAVAILABLE", "the upstream registry's answer is too large")
	case errors.As(err, &upstreamErr):
		slog.ErrorContext(c.Request.Context(), "oci upstream returned an error", "name", art.Name, "tenant_id", PrincipalFrom(c).TenantID, "status_code", upstreamErr.StatusCode)
		recordFetchHealthFailure(c, deps, PrincipalFrom(c), art, err)
		ociError(c, http.StatusBadGateway, "UNAVAILABLE", "the upstream registry returned an error")
	default:
		// Policy and bucket errors and network failures keep the shared
		// mapping.
		handleFetchError(c, deps, art, err)
	}
}
