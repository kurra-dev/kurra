package reservations

import "context"

// PurgeCheckers routes the purge check to the ecosystem's own checker, so
// each ecosystem registers the one for its version store. An ecosystem
// without a checker reports false: nothing is known to be purged, and
// releasing a name needs the explicit confirmation.
type PurgeCheckers map[string]PurgeChecker

// AllVersionsPurged implements PurgeChecker.
func (m PurgeCheckers) AllVersionsPurged(ctx context.Context, tenantID, ecosystem, name string) (bool, error) {
	c, ok := m[ecosystem]
	if !ok {
		return false, nil
	}
	return c.AllVersionsPurged(ctx, tenantID, ecosystem, name)
}

var _ PurgeChecker = PurgeCheckers(nil)

// HostedName is a package found in a hosted registry.
type HostedName struct {
	TenantID   string
	RegistryID string
	Name       string
}

// HostedNameFinder searches an ecosystem's hosted package rows across the
// organisation of the tenant, for the cross-registry reservation rule.
type HostedNameFinder interface {
	// FindHostedName returns a package whose name matches any of globs ("*"
	// matches any run of characters) in a hosted registry of the tenant's
	// organisation other than excludeRegistryID.
	FindHostedName(ctx context.Context, tenantID string, globs []string, excludeRegistryID string) (HostedName, bool, error)
}

// HostedNameFinders routes the search to the ecosystem's own finder. An
// ecosystem without one finds nothing.
type HostedNameFinders map[string]HostedNameFinder

// FindForPattern finds a package covered by the reservation pattern.
func (m HostedNameFinders) FindForPattern(ctx context.Context, tenantID, ecosystem, pattern, excludeRegistryID string) (HostedName, bool, error) {
	f, ok := m[ecosystem]
	if !ok {
		return HostedName{}, false, nil
	}
	globs, err := Globs(ecosystem, pattern)
	if err != nil {
		return HostedName{}, false, err
	}
	return f.FindHostedName(ctx, tenantID, globs, excludeRegistryID)
}
