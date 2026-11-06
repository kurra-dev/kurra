package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel/metric"
	"golang.org/x/sync/singleflight"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/homebrewpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	homebrewregistry "github.com/kurra-dev/kurra/internal/registry/homebrew"
)

const (
	// homebrewIndexTTL is how long a replica answers an index it just fetched
	// or confirmed without asking ghcr.io again: brew asks for one index per
	// formula in an install, and many installs share them.
	homebrewIndexTTL = 30 * time.Second
	// homebrewRevalidateTimeout bounds asking ghcr.io whether a stored index
	// is still current, including the wait for a turn to ask: the stored copy
	// is served when the answer does not come in time.
	homebrewRevalidateTimeout = 2 * time.Second
	// homebrewIndexFetchTimeout bounds a fetch with nothing stored to fall
	// back on. It outlasts the shared client's 60 s response header timeout.
	homebrewIndexFetchTimeout = 90 * time.Second
)

// homebrewIndexes serves bottle indexes by tag. An index a registry has been
// served is kept, so it is answered again whatever ghcr.io does: brew 7 stops
// an install when any index request fails. Everything it keeps in memory, and
// every fetch it shares between requests, is keyed by registry, so one
// tenant's request never gets another's result.
type homebrewIndexes struct {
	deps   Deps
	flight singleflight.Group

	mu    sync.Mutex
	fresh map[homebrewIndexKey]homebrewFresh

	// storedAge is the age (since ghcr.io last confirmed it) of every stored
	// index served without ghcr.io confirming it now.
	storedAge metric.Float64Histogram
	now       func() time.Time
}

type homebrewIndexKey struct{ registryID, repository, tag string }

type homebrewFresh struct {
	ix homebrewpackage.StoredIndex
	at time.Time
}

func newHomebrewIndexes(deps Deps) *homebrewIndexes {
	h := &homebrewIndexes{deps: deps, fresh: map[homebrewIndexKey]homebrewFresh{}, now: time.Now}
	if deps.MeterProvider != nil {
		age, err := deps.MeterProvider.Meter("kurra/homebrew").Float64Histogram("homebrew.index.stored_copy_age",
			metric.WithUnit("s"),
			metric.WithDescription("Age, since ghcr.io last confirmed it, of each stored bottle index served without ghcr.io confirming it now"),
			metric.WithExplicitBucketBoundaries(60, 3600, 86400, 7*86400, 30*86400))
		if err != nil {
			slog.Warn("homebrew: stored copy age histogram", "err", err)
		} else {
			h.storedAge = age
		}
	}
	return h
}

// homebrewOutcome is what one resolution of an index came to.
type homebrewOutcome struct {
	// status is 200 (ix is served), 404 (ghcr.io has no such tag) or 502.
	status int
	ix     homebrewpackage.StoredIndex
	// stored is set when ix is the stored copy, served without ghcr.io
	// confirming it now.
	stored bool
	// err is the upstream error behind a 502, when there was one.
	err error
}

// serve answers a GET or HEAD of repo's index for tag.
func (h *homebrewIndexes) serve(c *gin.Context, reg registries.Registry, repo, tag string) {
	ctx := c.Request.Context()
	principal := PrincipalFrom(c)
	adapter := homebrewAdapter(h.deps, repo)
	art := func(name, version string) registry.Artifact {
		return registry.Artifact{
			Ecosystem: homebrewregistry.Ecosystem, Name: name, Version: version, Path: "manifests/" + tag,
			UpstreamID: reg.ID, RegistryID: reg.ID, UpstreamCredentialID: reg.UpstreamCredentialID,
		}
	}

	// The name gates run before anything is fetched or written. A repository
	// the formula metadata names is that formula; one it does not (a removed
	// formula ghcr.io still serves) could be any formula its path maps back
	// to, and only the exact-name controls run over those.
	formula, _, known, err := h.deps.HomebrewMap.Formula(ctx, repo)
	if err != nil {
		slog.WarnContext(ctx, "homebrew: formula lookup failed", "repository", repo, "err", err)
		c.String(http.StatusBadGateway, "could not look the formula up")
		return
	}
	names := []string{formula}
	if !known {
		if names = homebrewpackage.Candidates(repo); len(names) == 0 {
			c.String(http.StatusNotFound, "unknown homebrew repository")
			return
		}
	}
	for _, name := range names {
		a := art(name, "")
		var err error
		if known {
			err = h.deps.Gateway.CheckNameGates(ctx, principal, a, adapter)
		} else {
			err = h.deps.Gateway.CheckExactNameGates(ctx, principal, a)
		}
		if !handleFetchError(c, h.deps, a, err) {
			return
		}
	}

	out := h.resolve(ctx, principal, reg, repo, tag, art(names[0], ""), adapter, formula, known)
	switch out.status {
	case http.StatusNotFound:
		c.String(http.StatusNotFound, "manifest unknown")
		return
	case http.StatusOK:
	default:
		if out.err != nil {
			handleFetchError(c, h.deps, art(names[0], ""), out.err)
			return
		}
		c.String(http.StatusBadGateway, "ghcr.io did not send a usable bottle index")
		return
	}

	// The version gates run before the index is served, stored or not.
	ix, err := homebrewpackage.ParseIndex(repo, out.ix.Body)
	if err != nil {
		slog.ErrorContext(ctx, "homebrew: stored index no longer parses", "repository", repo, "tag", tag, "err", err)
		c.String(http.StatusBadGateway, "the stored bottle index could not be read")
		return
	}
	if !handleFetchError(c, h.deps, art(ix.Formula, ix.Version), h.deps.Gateway.CheckNameGates(ctx, principal, art(ix.Formula, ix.Version), adapter)) {
		return
	}
	if out.stored && h.storedAge != nil {
		h.storedAge.Record(ctx, h.now().Sub(out.ix.VerifiedAt).Seconds())
	}
	writeHomebrewIndex(c, out.ix)
}

func writeHomebrewIndex(c *gin.Context, ix homebrewpackage.StoredIndex) {
	c.Header("Docker-Content-Digest", ix.Digest)
	c.Header("ETag", `"`+ix.Digest+`"`)
	ct := OCIManifestMediaType(ix.Body)
	if c.Request.Method == http.MethodHead {
		c.Header("Content-Type", ct)
		c.Header("Content-Length", strconv.Itoa(len(ix.Body)))
		c.Status(http.StatusOK)
		c.Writer.WriteHeaderNow()
		return
	}
	c.Data(http.StatusOK, ct, ix.Body)
}

// resolve finds what to answer for the index: an entry this replica fetched
// or confirmed in the last homebrewIndexTTL, else one shared resolution per
// registry, repository and tag, on a context of its own, so a client going
// away does not fail the others waiting on it.
func (h *homebrewIndexes) resolve(ctx context.Context, principal auth.Principal, reg registries.Registry, repo, tag string,
	art registry.Artifact, adapter *homebrewregistry.Adapter, formula string, known bool) homebrewOutcome {
	key := homebrewIndexKey{reg.ID, repo, tag}
	h.mu.Lock()
	f, ok := h.fresh[key]
	h.mu.Unlock()
	if ok && h.now().Sub(f.at) < homebrewIndexTTL {
		return homebrewOutcome{status: http.StatusOK, ix: f.ix}
	}
	v, _, _ := h.flight.Do(reg.ID+"\x00"+repo+"\x00"+tag, func() (any, error) {
		fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), homebrewIndexFetchTimeout)
		defer cancel()
		out := h.fetch(fctx, principal, reg, repo, tag, art, adapter, formula, known)
		if out.status == http.StatusOK && !out.stored {
			h.mu.Lock()
			h.fresh[key] = homebrewFresh{ix: out.ix, at: h.now()}
			h.mu.Unlock()
		}
		return out, nil
	})
	return v.(homebrewOutcome)
}

// fetch asks ghcr.io for the index. With a stored copy, it is one conditional
// request, bounded by homebrewRevalidateTimeout and made on the host's hit
// lane, and the stored copy is served on every answer but a new index (which
// is stored and served) or a 404 (passed on). That includes kurra's own
// refusals to send the request (backoff, quota, a full lane) and an index
// whose bytes do not match its digest. Without one, a new index is stored
// and served, a 404 passed on, and anything else is a 502.
func (h *homebrewIndexes) fetch(ctx context.Context, principal auth.Principal, reg registries.Registry, repo, tag string,
	art registry.Artifact, adapter *homebrewregistry.Adapter, formula string, known bool) homebrewOutcome {
	store := h.deps.HomebrewMap
	started := h.now()
	stored, have, err := store.StoredIndex(ctx, reg.ID, repo, tag)
	if err != nil {
		slog.WarnContext(ctx, "homebrew: stored index read failed", "repository", repo, "tag", tag, "err", err)
		have = false
	}
	call := cache.UpstreamCall{Principal: principal, Artifact: art, Adapter: adapter, Kind: cache.UpstreamMetadata, Throttled: true}
	get := func(ctx context.Context, etag string) (registry.MetadataResult, error) {
		return cache.CallUpstream(ctx, h.deps.Gateway, call, func(ctx context.Context, cred *registry.Credential) (registry.MetadataResult, error) {
			return adapter.FetchMetadata(ctx, art, cred, etag)
		})
	}

	if have {
		rctx, cancel := context.WithTimeout(cache.WithHitLane(ctx), homebrewRevalidateTimeout)
		res, err := get(rctx, stored.ETag)
		cancel()
		h.recordHealth(ctx, principal, art, res, err)
		switch {
		case err == nil && res.NotModified:
			return h.confirmed(ctx, reg, repo, tag, stored)
		case err == nil && res.StatusCode == http.StatusNotFound:
			return homebrewOutcome{status: http.StatusNotFound}
		case err == nil && res.StatusCode == http.StatusOK:
			if fresh, ok := verifiedIndex(res); ok {
				if fresh.Digest == stored.Digest {
					return h.confirmed(ctx, reg, repo, tag, stored)
				}
				fresh.FetchedAt, fresh.VerifiedAt = started, h.now()
				if h.keep(ctx, principal, reg, repo, tag, fresh, formula, known) {
					return homebrewOutcome{status: http.StatusOK, ix: fresh}
				}
			}
		}
		slog.InfoContext(ctx, "homebrew: serving the stored index", "repository", repo, "tag", tag,
			"status", res.StatusCode, "err", err, "verified_at", stored.VerifiedAt)
		return homebrewOutcome{status: http.StatusOK, ix: stored, stored: true}
	}

	res, err := get(ctx, "")
	h.recordHealth(ctx, principal, art, res, err)
	switch {
	case err != nil:
		return homebrewOutcome{status: http.StatusBadGateway, err: err}
	case res.StatusCode == http.StatusNotFound:
		return homebrewOutcome{status: http.StatusNotFound}
	case res.StatusCode == http.StatusOK:
		if fresh, ok := verifiedIndex(res); ok {
			fresh.FetchedAt, fresh.VerifiedAt = started, h.now()
			if h.keep(ctx, principal, reg, repo, tag, fresh, formula, known) {
				return homebrewOutcome{status: http.StatusOK, ix: fresh}
			}
		}
	}
	return homebrewOutcome{status: http.StatusBadGateway, err: upstreamStatusErr(art, res)}
}

// upstreamStatusErr is the error a non-200 answer stands for, nil for a 200
// whose body was not usable.
func upstreamStatusErr(art registry.Artifact, res registry.MetadataResult) error {
	if res.StatusCode == http.StatusOK || res.StatusCode == 0 {
		return nil
	}
	return &registry.ErrUpstreamStatus{Artifact: art, StatusCode: res.StatusCode}
}

// verifiedIndex is res's body as a stored index, ok only when ghcr.io's ETag
// is the quoted sha256 of exactly these bytes.
func verifiedIndex(res registry.MetadataResult) (homebrewpackage.StoredIndex, bool) {
	sum := sha256.Sum256(res.Body)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	if res.ETag != `"`+digest+`"` {
		return homebrewpackage.StoredIndex{}, false
	}
	return homebrewpackage.StoredIndex{Digest: digest, Body: res.Body, ETag: res.ETag}, true
}

// confirmed records that ghcr.io confirmed the stored copy, which this
// replica then answers for homebrewIndexTTL.
func (h *homebrewIndexes) confirmed(ctx context.Context, reg registries.Registry, repo, tag string, stored homebrewpackage.StoredIndex) homebrewOutcome {
	stored.VerifiedAt = h.now()
	if err := h.deps.HomebrewMap.VerifyIndex(ctx, reg.ID, repo, tag, stored.Digest, stored.VerifiedAt); err != nil {
		slog.WarnContext(ctx, "homebrew: recording a confirmed index failed", "repository", repo, "tag", tag, "err", err)
	}
	return homebrewOutcome{status: http.StatusOK, ix: stored}
}

// keep adds a new index's bottles to the map and stores it for the registry,
// before it is answered: brew 7 fetches the bottles alongside the index, and
// the bottle lookup waits for these rows. It reports whether the index can be
// served: it must parse, and name the formula the repository holds. A failed
// write is logged and the index still served; its bottles then miss the map
// and are refused until a later fetch writes them.
func (h *homebrewIndexes) keep(ctx context.Context, principal auth.Principal, reg registries.Registry, repo, tag string,
	fresh homebrewpackage.StoredIndex, formula string, known bool) bool {
	ix, err := homebrewpackage.ParseIndex(repo, fresh.Body)
	if err != nil {
		slog.WarnContext(ctx, "homebrew: unusable bottle index", "repository", repo, "tag", tag, "err", err)
		return false
	}
	if known && ix.Formula != formula {
		slog.ErrorContext(ctx, "homebrew: bottle index names another formula than its repository holds",
			"repository", repo, "tag", tag, "formula", formula, "index_formula", ix.Formula)
		return false
	}
	res, err := h.deps.HomebrewMap.PutBottles(ctx, ix.Rows(repo))
	if err != nil {
		slog.ErrorContext(ctx, "homebrew: adding an index's bottles to the map failed", "repository", repo, "tag", tag, "err", err)
	}
	for _, c := range res.Conflicts {
		slog.ErrorContext(ctx, "homebrew: bottle digest seen with a second identity; pulls of it are refused",
			"digest", c.Digest, "existing", c.Existing, "attempted", c.Attempted)
	}
	if err := h.deps.HomebrewMap.PutIndex(ctx, principal.TenantID, reg.ID, repo, tag, fresh); err != nil {
		slog.ErrorContext(ctx, "homebrew: storing an index failed", "repository", repo, "tag", tag, "err", err)
	}
	return true
}

// recordHealth records what ghcr.io's answer says about the registry's
// upstream: a 200 or 304 is a success, a 401 or 403 a failure because the
// credential was refused (which the stored copy would otherwise hide), and an
// upstream error status or a network failure a failure. kurra's own refusals
// to send the request say nothing about the upstream and are not recorded.
func (h *homebrewIndexes) recordHealth(ctx context.Context, principal auth.Principal, art registry.Artifact, res registry.MetadataResult, err error) {
	tracker := h.deps.Gateway.SelectHealthTracker(ctx, principal.OrganizationID)
	if tracker == nil {
		return
	}
	key := healthKey(principal.TenantID, art.UpstreamID)
	var st *registry.ErrUpstreamStatus
	var netErr net.Error
	switch {
	case err == nil && (res.StatusCode == http.StatusOK || res.NotModified):
		tracker.RecordSuccess(ctx, key)
	case err == nil && (res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden):
		if r, ok := tracker.(cache.HealthReasonRecorder); ok {
			r.RecordFailureReason(ctx, key, cache.HealthReasonCredentialRejected)
		} else {
			tracker.RecordFailure(ctx, key)
		}
	case errors.As(err, &st), errors.As(err, &netErr):
		tracker.RecordFailure(ctx, key)
	}
}
