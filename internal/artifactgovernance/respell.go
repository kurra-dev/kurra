package artifactgovernance

import (
	"context"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// StoredOverride is an override with the row it is stored in.
type StoredOverride struct {
	ID, TenantID string
	Override
}

// Respelled is one change made to bring the stored overrides to their
// canonical spelling: Was is now stored under Name and Version, or was Dropped
// because another override is.
type Respelled struct {
	ID, TenantID  string
	Was           Override
	Name, Version string
	Dropped       bool
}

// OverrideCanonicalizer is a store that can bring the overrides it holds to
// their canonical spelling.
type OverrideCanonicalizer interface {
	CanonicalizeOverrides(ctx context.Context) ([]Respelled, error)
}

// PlanRespelling returns the changes that leave each override under its
// CanonicalKey, and one override per key.
func PlanRespelling(stored []StoredOverride) []Respelled {
	type key struct{ tenant, ecosystem, name, version string }
	now := time.Now()
	groups := map[key][]StoredOverride{}
	var order []key
	for _, o := range stored {
		name, version := CanonicalKey(o.Ecosystem, o.Name, o.Version)
		k := key{o.TenantID, o.Ecosystem, name, version}
		if len(groups[k]) == 0 {
			order = append(order, k)
		}
		groups[k] = append(groups[k], o)
	}
	var out []Respelled
	for _, k := range order {
		group := groups[k]
		keep := 0
		for i := range group {
			if outlasts(group[i].Override, group[keep].Override, now) {
				keep = i
			}
		}
		for i, o := range group {
			if i != keep || o.Name != k.name || o.Version != k.version {
				out = append(out, Respelled{ID: o.ID, TenantID: o.TenantID, Was: o.Override, Name: k.name, Version: k.version, Dropped: i != keep})
			}
		}
	}
	return out
}

// outlasts reports whether a is kept rather than b, of two spellings of one
// override.
func outlasts(a, b Override, now time.Time) bool {
	live := func(o Override) bool { return o.ExpiresAt == nil || o.ExpiresAt.After(now) }
	if live(a) != live(b) {
		return live(a)
	}
	if (a.Decision == policy.Block) != (b.Decision == policy.Block) {
		return a.Decision == policy.Block
	}
	return a.SetAt.After(b.SetAt)
}

// AuditEvent is the record of the change in its tenant's audit log.
func (r Respelled) AuditEvent() audit.Event {
	now := r.Was
	now.Name, now.Version = r.Name, r.Version
	action := overrideAuditAction(now)
	reason := "stored under the name the registry serves the package by"
	if r.Dropped {
		action = clearAuditAction(r.Was)
		reason = "another override names the same package"
	}
	metadata := overrideAuditMetadata(r.Was, r.Was.Reason)
	metadata["previous_name"], metadata["change"] = r.Was.Name, reason
	if r.Was.Version != "" {
		metadata["previous_version"] = r.Was.Version
	}
	return audit.Event{
		Actor:    "system",
		Action:   action,
		Artifact: registry.Artifact{Ecosystem: r.Was.Ecosystem, Name: r.Name, Version: r.Version}.CacheKey(),
		TenantID: r.TenantID,
		Metadata: metadata,
	}
}
