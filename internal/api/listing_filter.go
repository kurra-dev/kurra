package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// listingMarks says, for a listing that carries a per-version or per-file
// marker (npm's "deprecated", PyPI's "yanked"), why a download will be
// refused: the version is refused by a gate (the blocked-artifact index) or is
// inside the minimum release age. Nothing is hidden from any listing: a refused
// version stays listed, so a client that asks for it, or whose range selects
// it, reaches the download and reads the reason there. The download gates
// enforce the policy; the marker only tells a client early. Every method is
// safe on a nil *listingMarks (nothing is marked).
type listingMarks struct {
	ctx     context.Context
	art     registry.Artifact
	rule    ageRule
	refused func(key string) string
}

// ageRule is the part of cache.AgeRule a listing uses.
type ageRule interface {
	Refusal(ctx context.Context, version string, releasedAt time.Time) string
	ReleaseTimes(ctx context.Context, versions []string) map[string]time.Time
}

// newListingMarks returns the marker for art's package for the caller's
// tenant, or nil when nothing is marked.
func newListingMarks(ctx context.Context, deps Deps, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) *listingMarks {
	var rule ageRule
	if deps.Gateway != nil {
		if r := deps.Gateway.MetadataAgeRule(ctx, principal, art, adapter); r != nil {
			rule = r
		}
	}
	refused := refusedMarker(ctx, deps, principal, art)
	if rule == nil && refused == nil {
		return nil
	}
	return &listingMarks{ctx: ctx, art: art, rule: rule, refused: refused}
}

// Active reports whether anything may be marked.
func (m *listingMarks) Active() bool { return m != nil }

// Mark returns the message to mark key (a version, or a file name for
// listings keyed by file), published at releasedAt (zero when the document
// gives no time), with; "" when its download will not be refused.
func (m *listingMarks) Mark(key string, releasedAt time.Time) string {
	if m == nil || key == "" {
		return ""
	}
	if m.refused != nil {
		if msg := m.refused(key); msg != "" {
			return msg
		}
	}
	if m.rule == nil {
		return ""
	}
	reason := m.rule.Refusal(m.ctx, key, releasedAt)
	if reason == "" {
		return ""
	}
	a := m.art
	a.Version = ""
	if a.Ecosystem == string(ecosystem.PyPI) {
		a.Path = key
	} else {
		a.Version = key
	}
	return ageBlockedMessage(a, reason)
}

// Times resolves publish times for versions a document lists without any.
func (m *listingMarks) Times(versions []string) map[string]time.Time {
	if m == nil || m.rule == nil {
		return nil
	}
	return m.rule.ReleaseTimes(m.ctx, versions)
}

// ageBlockedMessage is what a client is told about a version the minimum
// release age policy refuses. reason is the policy's own: how old the version
// is, the age it requires, and when it clears.
func ageBlockedMessage(art registry.Artifact, reason string) string {
	return policyRefusalMessage(art, "minimum release age policy", reason)
}

// refusedMarker returns, for a listing that carries a per-version or per-file
// marker, the message to mark a version refused by a gate with: why the
// download will be refused. The key is a version, or a file name for listings
// keyed by file. nil when the tenant has no refused versions of art's package
// or the lookup is unavailable; the download gate still refuses.
func refusedMarker(ctx context.Context, deps Deps, principal auth.Principal, art registry.Artifact) func(key string) string {
	if deps.BlockedArtifacts == nil {
		return nil
	}
	mark, _ := refusedMarks(ctx, deps.BlockedArtifacts, &deps, principal, art)
	return mark
}

// RefusedVersions lists the versions of a package a gate refused for a tenant
// (blockindex.Store).
type RefusedVersions interface {
	ActiveVersions(ctx context.Context, tenantID, ecosystem, name string) ([]blockindex.RefusedFile, error)
}

// HostedListingMarks is refusedMarker for a hosted registry's listing of art's
// package, which marks a version its downloads are refused like a mirror's
// listing does. fingerprint changes whenever what is marked does, for the
// listing's validator; it is empty when nothing is marked.
func HostedListingMarks(ctx context.Context, index RefusedVersions, principal auth.Principal, art registry.Artifact) (mark func(key string) string, fingerprint string) {
	if index == nil {
		return nil, ""
	}
	return refusedMarks(ctx, index, nil, principal, art)
}

// refusedMarks is refusedMarker over index; deps, when set, describes the
// advisories a message names.
func refusedMarks(ctx context.Context, index RefusedVersions, deps *Deps, principal auth.Principal, art registry.Artifact) (func(key string) string, string) {
	if principal.TenantID == "" {
		return nil, ""
	}
	refused, err := index.ActiveVersions(ctx, principal.TenantID, art.Ecosystem, art.Name)
	if err != nil {
		slog.WarnContext(ctx, "blocked versions lookup failed; not marking them", "ecosystem", art.Ecosystem, "name", art.Name, "err", err)
		return nil, ""
	}
	if len(refused) == 0 {
		return nil, ""
	}
	return func(key string) string {
		if key == "" {
			return ""
		}
		var verdict policy.Verdict
		var match *blockindex.RefusedFile
		for i, r := range refused {
			if r.Version != key && (r.Path == "" || path.Base(r.Path) != key) {
				continue
			}
			if match == nil {
				match = &refused[i]
			}
			verdict.Reasons = append(verdict.Reasons, r.Reasons...)
			verdict.References = append(verdict.References, r.References...)
		}
		if match == nil {
			return ""
		}
		a := art
		a.Version, a.Path = match.Version, match.Path
		return oneLine(blockedMessage(ctx, deps, a, verdict))
	}, refusedFingerprint(refused)
}

// refusedFingerprint is a digest of refused, the same whatever order the index
// listed it in.
func refusedFingerprint(refused []blockindex.RefusedFile) string {
	lines := make([]string, 0, len(refused))
	for _, r := range refused {
		lines = append(lines, strings.Join([]string{r.Version, r.Path, strings.Join(r.Reasons, "\x01"), strings.Join(r.References, "\x01")}, "\x00"))
	}
	slices.Sort(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\x02")))
	return hex.EncodeToString(sum[:8])
}
