package reservations

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// EverHosted is the record that a name was published to a hosted registry of
// a tenant. It outlives the content, the version and the registry.
type EverHosted struct {
	TenantID  string              `json:"tenant_id"`
	Ecosystem ecosystem.Ecosystem `json:"ecosystem" swaggertype:"string"`
	// Name is the normalised name key: groupId:artifactId for Maven.
	Name             string    `json:"name"`
	FirstRegistryID  string    `json:"first_registry_id"`
	FirstPublishedAt time.Time `json:"first_published_at"`
} //@name EverHosted

// ErrInvalidName is returned for a name that cannot be recorded (a Maven
// name without both groupId and artifactId, an empty name).
var ErrInvalidName = errors.New("reservations: invalid package name")

// NameKey is the key under which the ever-hosted record holds a name: the
// ecosystem's normalised name. Maven names are groupId:artifactId and
// Composer names vendor/name.
func NameKey(ecosystem ecosystem.Ecosystem, name string) (string, error) {
	if !ValidPatternEcosystem(ecosystem) {
		return "", fmt.Errorf("%w: unknown ecosystem %q", ErrInvalidName, ecosystem)
	}
	key := NormalizeName(ecosystem, name)
	if key == "" {
		return "", fmt.Errorf("%w: empty name", ErrInvalidName)
	}
	if ecosystem == registries.Maven {
		group, artifact, ok := strings.Cut(key, ":")
		if !ok || group == "" || artifact == "" || strings.Contains(artifact, ":") {
			return "", fmt.Errorf("%w: a Maven name is groupId:artifactId", ErrInvalidName)
		}
	}
	if ecosystem == registries.Composer {
		vendor, pkg, ok := strings.Cut(key, "/")
		if !ok || vendor == "" || pkg == "" || strings.Contains(pkg, "/") {
			return "", fmt.Errorf("%w: a Composer name is vendor/name", ErrInvalidName)
		}
	}
	return key, nil
}

// EverHostedFilter narrows ListEverHosted. Limit <= 0 means the default.
type EverHostedFilter struct {
	Ecosystem ecosystem.Ecosystem
	Cursor    string
	Limit     int
}

// EverHostedPage is one page of ListEverHosted results.
type EverHostedPage struct {
	Records    []EverHosted
	NextCursor string
	HasMore    bool
}

// EverHostedStore persists the ever-hosted record. Every method is scoped to
// one tenant.
type EverHostedStore interface {
	// RecordPublish records that name was published to the tenant's hosted
	// registry. It is idempotent and safe under concurrency: the first
	// call creates the record (created is true), later ones leave it
	// untouched and return it. ErrNotFound if registryID is not a hosted
	// registry of the tenant.
	RecordPublish(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name, registryID string) (rec EverHosted, created bool, err error)

	// Has reports whether the tenant ever hosted the name.
	Has(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (bool, error)

	// List returns the tenant's records ordered by ecosystem and name.
	List(ctx context.Context, tenantID string, filter EverHostedFilter) (EverHostedPage, error)

	// Remove deletes the record so a mirror can serve the name again.
	// ErrNotFound if there is none.
	Remove(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (EverHosted, error)
}

// PurgeChecker answers whether every version of a name has been purged from
// every hosted registry of the tenant. It guards the release of an
// ever-hosted name: releasing is allowed outright when nothing is left to
// serve. Each ecosystem answers it from its own version store (see
// PurgeCheckers); the admin API treats an ecosystem without a checker as
// "not purged" and asks for an explicit confirmation instead.
type PurgeChecker interface {
	AllVersionsPurged(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (bool, error)
}
