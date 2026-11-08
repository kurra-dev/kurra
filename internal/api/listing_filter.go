package api

import (
	"context"
	"log/slog"
	"path"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/fileversion"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// listingMarks says, for a listing that carries a per-version or per-file
// marker (npm's "deprecated", PyPI's "yanked"), why a download will be
// refused: the governance blocklist blocks it (asked live, see Prepare), a gate
// refused it before (the blocked-artifact index), or it is inside the minimum
// release age. Nothing is hidden from any listing: a refused
// version stays listed, so a client that asks for it, or whose range selects
// it, reaches the download and reads the reason there. The download gates
// enforce the policy; the marker only tells a client early. Every method is
// safe on a nil *listingMarks (nothing is marked).
type listingMarks struct {
	ctx       context.Context
	deps      Deps
	principal auth.Principal
	art       registry.Artifact
	rule      ageRule
	refused   func(key string) string
	// blocked is the governance blocklist's message per version, asked live
	// by Prepare; versionOf maps a key to its version.
	blocked   func(version string) string
	versionOf func(key string) string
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
	if rule == nil && refused == nil && !deps.Gateway.HasBlocklist() {
		return nil
	}
	m := &listingMarks{ctx: ctx, deps: deps, principal: principal, art: art, rule: rule, refused: refused}
	if art.Ecosystem == string(ecosystem.PyPI) {
		m.versionOf = func(file string) string {
			v, _ := fileversion.PyPI(art.Name, file)
			return v
		}
	}
	return m
}

// Active reports whether anything may be marked.
func (m *listingMarks) Active() bool { return m != nil }

// Prepare asks the governance blocklist about every key the listing holds at
// once, so a block shows before anyone has tried the download.
func (m *listingMarks) Prepare(keys []string) {
	if m == nil || !m.deps.Gateway.HasBlocklist() {
		return
	}
	versions := keys
	if m.versionOf != nil {
		seen := map[string]bool{}
		versions = versions[:0:0]
		for _, k := range keys {
			if v := m.versionOf(k); v != "" && !seen[v] {
				seen[v] = true
				versions = append(versions, v)
			}
		}
	}
	a := m.art
	a.Version, a.Path, a.Hosted = "", "", false
	m.blocked, _ = BlocklistMarks(m.ctx, m.deps.Gateway, m.principal, a, versions)
}

// Mark returns the message to mark key (a version, or a file name for
// listings keyed by file), published at releasedAt (zero when the document
// gives no time), with; "" when its download will not be refused.
func (m *listingMarks) Mark(key string, releasedAt time.Time) string {
	if m == nil || key == "" {
		return ""
	}
	if m.blocked != nil {
		v := key
		if m.versionOf != nil {
			v = m.versionOf(key)
		}
		if msg := m.blocked(v); v != "" && msg != "" {
			return msg
		}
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
	if deps.BlockedArtifacts == nil || principal.TenantID == "" {
		return nil
	}
	refused, err := deps.BlockedArtifacts.ActiveVersions(ctx, principal.TenantID, art.Ecosystem, art.Name)
	if err != nil {
		slog.WarnContext(ctx, "blocked versions lookup failed; not marking them", "ecosystem", art.Ecosystem, "name", art.Name, "err", err)
		return nil
	}
	if len(refused) == 0 {
		return nil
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
		return oneLine(blockedMessage(ctx, &deps, a, verdict))
	}
}
