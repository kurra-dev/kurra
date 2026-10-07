package api

import (
	"context"
	"log/slog"
	"path"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registry"
)

// listingFilter hides versions from one package's metadata listing that a
// download would refuse: too-new versions (minimum release age) and versions
// a gate has refused for the tenant (the blocked-artifact index). A resolver
// then falls back to an allowed version instead of failing at download. The
// download gates enforce the policy; this is the listing-side convenience,
// so every method is safe on a nil *listingFilter (nothing applies: serve the
// document as it came).
type listingFilter struct {
	ctx  context.Context
	rule cache.AgeRule
	// blocked holds the refused versions and file names, the two keys a
	// listing passes to Hides.
	blocked map[string]bool
}

// newListingFilter returns the filter for art's package for the caller's
// tenant, or nil when nothing is hidden.
func newListingFilter(ctx context.Context, deps Deps, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) *listingFilter {
	var rule cache.AgeRule
	if deps.Gateway != nil {
		rule = deps.Gateway.MetadataAgeRule(ctx, principal, art, adapter)
	}
	blocked := blockedListingKeys(ctx, deps, principal, art)
	if len(blocked) > 0 {
		recordListing(ctx, deps, principal, art)
	}
	if rule == nil && len(blocked) == 0 {
		return nil
	}
	return &listingFilter{ctx: ctx, rule: rule, blocked: blocked}
}

// listingRecorder counts a listing that hid refused versions;
// *blockindex.Recorder satisfies it.
type listingRecorder interface {
	RecordListing(ctx context.Context, tenantID, ecosystem, name string)
}

// recordListing counts this listing against the package's hidden versions,
// so a resolver steered away from them still shows as a refused request.
func recordListing(ctx context.Context, deps Deps, principal auth.Principal, art registry.Artifact) {
	if deps.Gateway == nil {
		return
	}
	if r, ok := deps.Gateway.Refusals.(listingRecorder); ok {
		r.RecordListing(ctx, principal.TenantID, art.Ecosystem, art.Name)
	}
}

// blockedListingKeys reads the tenant's actively refused versions of art's
// package. A lookup error hides nothing: the download gate still refuses.
func blockedListingKeys(ctx context.Context, deps Deps, principal auth.Principal, art registry.Artifact) map[string]bool {
	if deps.BlockedArtifacts == nil || principal.TenantID == "" {
		return nil
	}
	refused, err := deps.BlockedArtifacts.ActiveVersions(ctx, principal.TenantID, art.Ecosystem, art.Name)
	if err != nil {
		slog.WarnContext(ctx, "blocked versions lookup failed; listing them", "ecosystem", art.Ecosystem, "name", art.Name, "err", err)
		return nil
	}
	if len(refused) == 0 {
		return nil
	}
	keys := make(map[string]bool, 2*len(refused))
	for _, r := range refused {
		if r.Version != "" {
			keys[r.Version] = true
		}
		if r.Path != "" {
			keys[path.Base(r.Path)] = true
		}
	}
	return keys
}

// Active reports whether anything is hidden.
func (f *listingFilter) Active() bool { return f != nil }

// Hides reports whether version (a version, or a file name for listings
// keyed by file), published at releasedAt (zero when the document gives no
// time), is kept out of the listing.
func (f *listingFilter) Hides(version string, releasedAt time.Time) bool {
	if f == nil {
		return false
	}
	if f.blocked[version] {
		return true
	}
	return f.rule != nil && f.rule.Hides(f.ctx, version, releasedAt)
}

// Times resolves publish times for versions a document lists without any.
// Only the age rule needs them.
func (f *listingFilter) Times(versions []string) map[string]time.Time {
	if f == nil || f.rule == nil {
		return nil
	}
	return f.rule.ReleaseTimes(f.ctx, versions)
}
