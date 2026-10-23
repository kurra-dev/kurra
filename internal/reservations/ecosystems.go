package reservations

import (
	"context"
	"strings"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

// PurgeCheckers routes the purge check to the ecosystem's own checker, so
// each ecosystem registers the one for its version store. An ecosystem
// without a checker reports false: nothing is known to be purged, and
// releasing a name needs the explicit confirmation.
type PurgeCheckers map[string]PurgeChecker

// AllVersionsPurged implements PurgeChecker.
func (m PurgeCheckers) AllVersionsPurged(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (bool, error) {
	c, ok := m[string(ecosystem)]
	if !ok {
		return false, nil
	}
	return c.AllVersionsPurged(ctx, tenantID, ecosystem, name)
}

var _ PurgeChecker = PurgeCheckers(nil)

// LikePattern turns a glob ("*" any run of characters) into a SQL LIKE
// pattern matching the same names, escaping LIKE's own wildcards.
func LikePattern(glob string) string {
	var b strings.Builder
	for _, r := range glob {
		switch r {
		case '*':
			b.WriteByte('%')
		case '%', '_', '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// HostedName is a package found in a hosted registry.
type HostedName struct {
	TenantID   string
	RegistryID string
	Name       string
}

// NameScope is how far a hosted-name search reaches. A tenant's package names
// are its own data, so a search reaches other tenants only on behalf of an
// organization-wide decision.
type NameScope int

const (
	// ScopeTenant searches the given tenant's hosted registries only. It is
	// the zero value, so a caller that sets no scope gets the narrow one.
	ScopeTenant NameScope = iota
	// ScopeOrganization searches every tenant of the given tenant's
	// organization.
	ScopeOrganization
)

// OrgWide reports whether the search reaches the whole organization. A finder
// binds it as the first operand of "(? OR t.id = ?)" next to the organization
// predicate, so the query text stays constant.
func (s NameScope) OrgWide() bool { return s == ScopeOrganization }

// HostedNameFinder searches an ecosystem's hosted package rows, within the
// reach of a NameScope, for the cross-registry reservation rule.
type HostedNameFinder interface {
	// FindHostedName returns a package whose name matches any of globs ("*"
	// matches any run of characters) in a hosted registry other than
	// excludeRegistryID, among the tenants scope reaches from tenantID.
	FindHostedName(ctx context.Context, scope NameScope, tenantID string, globs []string, excludeRegistryID string) (HostedName, bool, error)
}

// HostedNameFinders routes the search to the ecosystem's own finder. An
// ecosystem without one finds nothing.
type HostedNameFinders map[string]HostedNameFinder

// FindForPattern finds a package covered by the reservation pattern.
func (m HostedNameFinders) FindForPattern(ctx context.Context, scope NameScope, tenantID string, eco ecosystem.Ecosystem, pattern, excludeRegistryID string) (HostedName, bool, error) {
	f, ok := m[string(eco)]
	if !ok {
		return HostedName{}, false, nil
	}
	globs, err := Globs(eco, pattern)
	if err != nil {
		return HostedName{}, false, err
	}
	return f.FindHostedName(ctx, scope, tenantID, globs, excludeRegistryID)
}
