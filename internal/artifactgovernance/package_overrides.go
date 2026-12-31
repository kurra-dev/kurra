package artifactgovernance

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/policy"
)

// ErrNoPackageOverrides is returned by GuardedStore.PackageOverrides when the
// store under it cannot read a package's overrides together; the caller reads
// them one version at a time instead.
var ErrNoPackageOverrides = errors.New("artifactgovernance: the store cannot read a package's overrides together")

// PackageOverrideLister is a Store that can read every unexpired override of
// one package in one query, for judging many of its versions at once.
type PackageOverrideLister interface {
	// PackageOverrides returns the unexpired overrides that may cover some
	// version of (ecosystem, name), whole-package rows included, under every
	// spelling GetOverride matches: the hosted package's when hosted, the
	// mirrors' otherwise.
	PackageOverrides(ctx context.Context, tenantID, ecosystem, name string, hosted bool) ([]Override, error)
}

// EcosystemOverrideLister is a Store that can read every unexpired override
// of one ecosystem in one query, for judging every package of a registry at
// once: its hosted packages' when hosted, its mirrors' otherwise.
type EcosystemOverrideLister interface {
	EcosystemOverrides(ctx context.Context, tenantID, ecosystem string, hosted bool) ([]Override, error)
}

// StoredEcosystem is the ecosystem the overrides of ecosystem's hosted
// packages (hosted) or mirrors' packages are stored under: a hosted package
// and the mirrors' package of the same name are overridden apart.
func StoredEcosystem(ecosystem string, hosted bool) string {
	if hosted {
		return catalog.HostedEcosystem(ecosystem)
	}
	return ecosystem
}

// EcosystemOverrides is the store's EcosystemOverrides, with Barred set on
// each allow as GetOverride sets it.
func (g GuardedStore) EcosystemOverrides(ctx context.Context, tenantID, ecosystem string, hosted bool) ([]Override, error) {
	lister, ok := g.Store.(EcosystemOverrideLister)
	if !ok {
		return nil, ErrNoPackageOverrides
	}
	overrides, err := lister.EcosystemOverrides(ctx, tenantID, ecosystem, hosted)
	if err != nil {
		return nil, err
	}
	return g.bar(ctx, tenantID, ecosystem, overrides)
}

// bar sets Barred on each allow of overrides, as GetOverride does.
func (g GuardedStore) bar(ctx context.Context, tenantID, ecosystem string, overrides []Override) ([]Override, error) {
	if !slices.ContainsFunc(overrides, func(o Override) bool { return o.Decision == policy.Allow }) {
		return overrides, nil
	}
	if g.Floors == nil {
		return nil, errNoFloors
	}
	f, err := g.Floors.Floors(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	barred := f.Barred(ecosystem)
	for i := range overrides {
		if overrides[i].Decision == policy.Allow {
			overrides[i].Barred = barred
		}
	}
	return overrides, nil
}

// PackageOverrides is the store's PackageOverrides, with Barred set on each
// allow as GetOverride sets it.
func (g GuardedStore) PackageOverrides(ctx context.Context, tenantID, ecosystem, name string, hosted bool) ([]Override, error) {
	lister, ok := g.Store.(PackageOverrideLister)
	if !ok {
		return nil, ErrNoPackageOverrides
	}
	overrides, err := lister.PackageOverrides(ctx, tenantID, ecosystem, name, hosted)
	if err != nil {
		return nil, err
	}
	return g.bar(ctx, tenantID, ecosystem, overrides)
}

// ResolveOverride picks from a package's overrides (PackageOverrides) the one
// GetOverride returns for version: of the unexpired rows matching a spelling
// of the name and either a spelling of the version or every version, one
// naming the version before a whole-package one, a block before an allow, the
// newest first. An exception limited to one gate is the exception to that: it
// does not lift a block of the whole package.
func ResolveOverride(overrides []Override, ecosystem, name, version string) (Override, bool) {
	names, versions := Spellings(ecosystem, name, version)
	now := time.Now()
	var best Override
	found := false
	for _, o := range overrides {
		if o.ExpiresAt != nil && !o.ExpiresAt.After(now) {
			continue
		}
		nameMatches := slices.Contains(names, o.Name) ||
			o.Decision == policy.Block && BlockKey(ecosystem, o.Name) == BlockKey(ecosystem, names[0])
		if !nameMatches || o.Version != "" && !slices.Contains(versions, o.Version) {
			continue
		}
		if !found || precedes(o, best) {
			best, found = o, true
		}
	}
	return best, found
}

// precedes reports whether a wins over b in GetOverride's order.
func precedes(a, b Override) bool {
	if ra, rb := precedence(a), precedence(b); ra != rb {
		return ra < rb
	}
	return a.SetAt.After(b.SetAt)
}

// precedence ranks an override among those matching one version, lowest first.
func precedence(o Override) int {
	switch {
	case o.Version != "" && o.Decision == policy.Block:
		return 0
	case o.Version != "" && (o.Scope == "" || o.Scope == ScopeAll):
		return 1
	case o.Version == "" && o.Decision == policy.Block:
		return 2
	case o.Version != "":
		return 3
	}
	return 4
}
