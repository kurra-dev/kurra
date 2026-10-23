package reservations

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/rbac"
)

// Guardrail decides whether an exact name may be published or reserved
// without shadowing a package the tenant's mirrors serve. It asks the
// ecosystem's Prober, unless the name is already in the ever-hosted record
// (the mirrors already refuse it, nothing is left to protect) or carries an
// override. An ecosystem with no Prober is not checked.
type Guardrail struct {
	Probers    map[ecosystem.Ecosystem]Prober
	Overrides  OverrideStore
	EverHosted EverHostedStore
}

// Verdict is the guardrail's answer.
type Verdict struct {
	// Refused is true when a mirror serves the name and no override covers
	// it. Reason is the message to answer with.
	Refused bool
	Reason  string
	// Found are the mirrors that serve the name.
	Found []MirrorRef
	// FromCache is true when the refusal rests on a mirror's own cache
	// records because its upstream could not be asked.
	FromCache bool
	// Warnings are reported, and audited, when the action goes ahead.
	Warnings []Warning
}

func mirrorIDs(refs []MirrorRef) []string {
	ids := make([]string, len(refs))
	for i, r := range refs {
		ids[i] = r.ID
	}
	return ids
}

func mirrorSlugs(refs []MirrorRef) string {
	slugs := make([]string, len(refs))
	for i, r := range refs {
		slugs[i] = r.Slug
	}
	return strings.Join(slugs, ", ")
}

// MissingProbers returns the names, sorted, of the ecosystems in want that
// have no Prober. CheckName and CheckReservation skip such an ecosystem
// without a word, so a build that serves hosted registries checks this once
// at startup.
func (g *Guardrail) MissingProbers(want []ecosystem.Ecosystem) []string {
	var missing []string
	for _, eco := range want {
		if g == nil || g.Probers[eco] == nil {
			missing = append(missing, string(eco))
		}
	}
	slices.Sort(missing)
	return missing
}

// CheckName applies the guardrail to publishing or reserving the exact name.
func (g *Guardrail) CheckName(ctx context.Context, organizationID, tenantID string, eco ecosystem.Ecosystem, name string) (Verdict, error) {
	prober := g.Probers[eco]
	if prober == nil {
		return Verdict{}, nil
	}
	key, err := NameKey(eco, name)
	if err != nil {
		return Verdict{}, err
	}
	hosted, err := g.EverHosted.Has(ctx, tenantID, eco, key)
	if err != nil {
		return Verdict{}, err
	}
	if hosted {
		return Verdict{}, nil
	}
	if _, overridden, err := g.Overrides.Get(ctx, tenantID, eco, key); err != nil || overridden {
		return Verdict{}, err
	}

	res, err := prober.Probe(ctx, organizationID, tenantID, eco, key)
	if err != nil {
		return Verdict{}, err
	}
	switch res.Outcome {
	case ProbePublic:
		how := "serves"
		if res.FromCache {
			how = "is known to have served (its upstream could not be reached, but its cache holds a record of)"
		}
		return Verdict{
			Refused: true, Found: res.Found, FromCache: res.FromCache,
			Reason: fmt.Sprintf("the name %q is already public: the mirror %s %s it, and a hosted registry would make every mirror of this tenant refuse it; "+
				"a user with the "+string(rbac.PermissionRegistriesAdmin)+" permission must record a shadow_public_override for the name first",
				key, mirrorSlugs(res.Found), how),
		}, nil
	case ProbeUnavailable:
		return Verdict{Warnings: []Warning{{
			Kind: WarnProbeUnavailable, Ecosystem: eco, Name: key, MirrorRegistryIDs: mirrorIDs(res.Failed),
			Message: fmt.Sprintf("could not check whether %q is already public: the upstream of mirror %s could not be asked and the cache has no record of the name; going ahead",
				key, mirrorSlugs(res.Failed)),
		}}}, nil
	}
	return Verdict{}, nil
}

// CheckReservation applies the guardrail to reserving pattern, normalised for
// the ecosystem. An exact name is probed like a publish. A namespace or glob
// has no exact-name endpoint to ask, so it only produces a warning that the
// mirrors will refuse everything it covers.
func (g *Guardrail) CheckReservation(ctx context.Context, organizationID, tenantID string, eco ecosystem.Ecosystem, pattern string) (Verdict, error) {
	if g.Probers[eco] == nil {
		return Verdict{}, nil
	}
	if IsExactName(eco, pattern) {
		return g.CheckName(ctx, organizationID, tenantID, eco, pattern)
	}
	return Verdict{Warnings: []Warning{{
		Kind: WarnPublicPrefix, Ecosystem: eco, Name: pattern,
		Message: fmt.Sprintf("every name %q covers is refused by this tenant's mirrors from now on; the names were not checked against the mirrors' upstreams, so make sure it covers no public package you install", pattern),
	}}}, nil
}
