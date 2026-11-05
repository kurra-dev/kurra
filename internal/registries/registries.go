// Package registries is a tenant's named package registries: each is
// either a mirror of an upstream or a hosted origin, with its own slug,
// settings and lifecycle. Not to be confused with internal/registry, the
// per-ecosystem protocol adapter package.
package registries

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

// Ecosystems lists every ecosystem a registry can have, in
// ecosystem.All's order. The migration's check constraint repeats it;
// TestEcosystemCheckMatchesList in the postgres package keeps them in step.
var Ecosystems = slices.Clone(ecosystem.All)

// Kind is what a registry is.
type Kind string

const (
	KindMirror Kind = "mirror"
	KindHosted Kind = "hosted"
)

// State is a registry's lifecycle state.
type State string

const (
	StateActive State = "active"
	// StateRemoved is a soft delete: the registry serves nothing and can be
	// restored until its retention period ends. The row stays so the slug
	// is never reused.
	StateRemoved State = "removed"
	// StatePurged means the content is gone for good; the row remains for
	// the same reason.
	StatePurged State = "purged"
)

// Retention period bounds, in days. A new registry that does not set one
// gets DefaultRetentionDays.
const (
	DefaultRetentionDays = 30
	MinRetentionDays     = 1
	MaxRetentionDays     = 3650
)

// Addressing is how clients reach a registry.
type Addressing string

const (
	// AddressingPath serves at /<ecosystem>/<slug>/...
	AddressingPath Addressing = "path"
	// AddressingHostname serves at <slug>.<base domain>.
	AddressingHostname Addressing = "hostname"
)

// SettingHelmOCI marks a helm registry as an OCI registry (hostname
// addressed) rather than a classic chart repository (path addressed).
const SettingHelmOCI = "oci"

// ValidEcosystem reports whether e is a known ecosystem.
func ValidEcosystem(e string) bool {
	_, ok := ecosystem.Parse(e)
	return ok
}

// AddressingFor decides how a registry of eco is addressed.
// OCI and Terraform need a host of their own (OCI fixes /v2/ at the host
// root, Terraform discovery is per host); everything else shares the
// path-prefixed API host. Helm depends on its settings. The second result
// is false for an unknown ecosystem.
func AddressingFor(eco ecosystem.Ecosystem, settings map[string]any) (Addressing, bool) {
	d, ok := ecosystem.Get(eco)
	if !ok {
		return "", false
	}
	switch d.Hostname {
	case ecosystem.HostnameAlways:
		return AddressingHostname, true
	case ecosystem.HostnamePerRegistry:
		// Helm is the one such ecosystem: an OCI registry has a host of its
		// own, a classic chart repository a path prefix.
		if oci, _ := settings[SettingHelmOCI].(bool); oci {
			return AddressingHostname, true
		}
	}
	return AddressingPath, true
}

// KindsFor lists the kinds a registry of eco can be: every known ecosystem
// can be mirrored, and only a hosted-capable one can be hosted. It is nil for
// an unknown ecosystem.
func KindsFor(eco ecosystem.Ecosystem) []Kind {
	d, ok := ecosystem.Get(eco)
	if !ok {
		return nil
	}
	return kindsFor(d)
}

func kindsFor(d ecosystem.Descriptor) []Kind {
	if d.HostedCapable {
		return []Kind{KindMirror, KindHosted}
	}
	return []Kind{KindMirror}
}

// KindAllowed reports whether a registry of eco can be of kind.
func KindAllowed(eco ecosystem.Ecosystem, kind Kind) bool {
	return slices.Contains(KindsFor(eco), kind)
}

// pinnedUpstreams are the ecosystems whose mirrors can only read one
// upstream. Homebrew's bottle identities are shared by every homebrew
// registry, so they must all read ghcr.io.
var pinnedUpstreams = map[ecosystem.Ecosystem]string{
	ecosystem.Homebrew: "https://ghcr.io",
}

// PinnedUpstream is the one upstream a mirror of eco can read, if it has one.
func PinnedUpstream(eco ecosystem.Ecosystem) (string, bool) {
	u, ok := pinnedUpstreams[eco]
	return u, ok
}

// NormalizeUpstream returns raw as it is stored for a mirror of eco: an
// ecosystem with a pinned upstream drops a trailing slash.
func NormalizeUpstream(eco ecosystem.Ecosystem, raw string) string {
	if _, ok := pinnedUpstreams[eco]; ok {
		return strings.TrimRight(raw, "/")
	}
	return raw
}

// UpstreamAllowed reports whether a mirror of eco can read raw, once
// normalized.
func UpstreamAllowed(eco ecosystem.Ecosystem, raw string) bool {
	pinned, ok := pinnedUpstreams[eco]
	return !ok || NormalizeUpstream(eco, raw) == pinned
}

// Registry is one registry of a tenant. The identity fields (tenant,
// ecosystem, kind, addressing, slug) never change after creation; lockfiles
// record the registry's URL. A hostname-addressed registry can gain more
// hosts (see HostnameStore), but its platform host never goes away.
type Registry struct {
	ID          string              `json:"id"`
	TenantID    string              `json:"tenant_id"`
	Ecosystem   ecosystem.Ecosystem `json:"ecosystem" swaggertype:"string"`
	Kind        Kind                `json:"kind"`
	Addressing  Addressing          `json:"addressing"`
	Slug        string              `json:"slug"`
	DisplayName string              `json:"display_name"`
	// Hostname is the primary public host for hostname-addressed registries,
	// empty otherwise: <slug>.<base domain> unless a custom host was made the
	// primary (see HostnameStore).
	Hostname string `json:"hostname,omitempty"`
	// CustomHostname is read by Create only: a host to make the primary
	// instead of the platform one, checked with ValidateCustomHostname. The
	// platform host is created either way.
	CustomHostname string `json:"-"`
	// Hostnames is every host of a hostname-addressed registry, the primary
	// first. The API fills it; the store's own reads leave it empty.
	Hostnames []RegistryHostname `json:"hostnames,omitempty"`
	Settings  map[string]any     `json:"settings"`
	// UpstreamURL is set for mirrors only.
	UpstreamURL string `json:"upstream_url,omitempty"`
	// UpstreamCredentialID optionally names the credential a mirror
	// authenticates upstream with: an internal/upstreamcred credential of
	// the same tenant.
	UpstreamCredentialID string `json:"upstream_credential_id,omitempty"`
	// RetentionDays is how long a removed registry stays restorable.
	RetentionDays int `json:"retention_days"`
	// SeedKey names which default mirror this is when kurra created it as
	// one of a tenant's defaults (see EnsureSeedMirrors); empty for every
	// registry an admin created. Set only by the seeder.
	SeedKey string `json:"seed_key,omitempty"`
	// StrictMode is set for hosted registries only (nil for mirrors): when
	// true, only publishes of names a reservation of this registry covers
	// are accepted. Create defaults it to true.
	StrictMode *bool     `json:"strict_mode,omitempty"`
	State      State     `json:"state"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
	// DeletedAt is when the registry was removed; set while removed or
	// purged, cleared by a restore.
	DeletedAt *time.Time `json:"deleted_at,omitempty"`
	PurgedAt  *time.Time `json:"purged_at,omitempty"`
	// ContentDeletedAt is when the content delete of a purge finished. A
	// purged registry without it is still to be cleaned up.
	ContentDeletedAt *time.Time `json:"content_deleted_at,omitempty"`
	// TenantRemoved is true when the registry's tenant is removed. Set by the
	// lookups the Resolver uses; the registry itself keeps its State.
	TenantRemoved bool `json:"-"`
	// CredentialRecommended is true for a Docker Hub mirror that has no
	// upstream credential: it still works, on the anonymous pull limit shared
	// by every anonymous caller of the same egress address. Computed on every
	// response and never stored. Read only.
	CredentialRecommended bool `json:"credential_recommended,omitempty"`
	// Warnings are conditions an admin should know about, computed from the
	// other fields on every response and never stored. Read only.
	Warnings []string `json:"warnings,omitempty"`
	// Delivery is how the registry delivers artifact bytes: its configured
	// delivery_mode (its own, inherited from the tenant, or the proxy
	// default) and the mode actually used. Computed on every response and
	// never stored. Read only.
	Delivery *EffectiveDelivery `json:"delivery,omitempty"`
	// DeliveryCapability is what the redirect delivery mode can do for this
	// ecosystem and kind. Read only.
	DeliveryCapability *DeliveryCapability `json:"delivery_capability,omitempty"`

	// Environment is what a response needs beyond the registry's own fields
	// to compute its read-only parts. The API fills it in; nil leaves those
	// parts out. Never stored or serialised itself.
	Environment *Environment `json:"-"`
} //@name Registry

// Environment is the tenant state a registry response is computed against.
type Environment struct {
	// StorageConfigured is false while the tenant has no bucket: the
	// registry can't fetch, serve or publish anything.
	StorageConfigured bool
	// CanPresign reports whether the tenant's storage mints presigned URLs.
	CanPresign bool
	// TenantSettings are the tenant's effective settings (organization
	// values merged in), for the inherited delivery_mode.
	TenantSettings map[string]any
}

// StoragePrefix is the key prefix under which a registry keeps all of its
// objects in its tenant's bucket. Deleting a registry's content is a delete
// of this prefix.
func StoragePrefix(registryID string) string { return registryID + "/" }

// MirrorPrefix is the key prefix under which a mirror caches what it fetches:
// its storage prefix plus a component naming its current upstream. Pointing
// the mirror at another upstream therefore starts an empty cache instead of
// serving what the old upstream sent. It is under StoragePrefix, so deleting
// the registry's content still deletes it.
func MirrorPrefix(r Registry) string {
	u := strings.ToLower(strings.TrimRight(strings.TrimSpace(r.UpstreamURL), "/"))
	sum := sha256.Sum256([]byte(u))
	return StoragePrefix(r.ID) + "u" + hex.EncodeToString(sum[:6]) + "/"
}

// ValidateRetentionDays reports whether d is an allowed retention period.
func ValidateRetentionDays(d int) error {
	if d < MinRetentionDays || d > MaxRetentionDays {
		return fmt.Errorf("%w: retention_days must be between %d and %d", ErrInvalid, MinRetentionDays, MaxRetentionDays)
	}
	return nil
}

// RetentionEnd is when a removed registry stops being restorable: its
// removal time plus its retention period. It is the zero time for a
// registry that is not removed.
func RetentionEnd(r Registry) time.Time {
	if r.State != StateRemoved || r.DeletedAt == nil {
		return time.Time{}
	}
	// UTC so a day is always 24h; local calendar days shift across DST.
	return r.DeletedAt.UTC().AddDate(0, 0, r.RetentionDays)
}

// RestoreCutoff is the oldest removal time that can still be restored at now
// under a retention period of retentionDays: something removed at or before
// the cutoff is past its retention (the same rule as PastRetention), for
// content removed one item at a time instead of a whole registry.
func RestoreCutoff(retentionDays int, now time.Time) time.Time {
	return now.UTC().AddDate(0, 0, -retentionDays)
}

// PastRetention reports whether r is a removed registry whose retention
// period has ended at now: it can no longer be restored and is due to be
// purged. Active and purged registries are never past retention.
func PastRetention(r Registry, now time.Time) bool {
	end := RetentionEnd(r)
	return !end.IsZero() && !now.Before(end)
}

// ErrNotFound is returned when no live registry matches.
var ErrNotFound = errors.New("registries: not found")

// ErrConflict is returned by Create when the slug (or hostname) is taken.
// Slugs are never reused, so removed registries still hold theirs.
var ErrConflict = errors.New("registries: slug already in use")

// ErrInvalid is returned by Create for a registry that breaks a structural
// rule (unknown ecosystem or kind, mirror without an upstream URL, ...).
var ErrInvalid = errors.New("registries: invalid registry")

// ErrCredentialNotBound is returned by Create and Update when the upstream
// credential is not bound to the registry's upstream url.
var ErrCredentialNotBound = errors.New("registries: the upstream credential is not bound to this upstream url")

// ErrAddressingChange is returned by Update when new settings would change
// how the registry is addressed.
var ErrAddressingChange = errors.New("registries: settings would change the registry's addressing")

// ErrState is returned when a lifecycle change does not apply to the
// registry's current state (removing a removed registry, ...).
var ErrState = errors.New("registries: registry is in the wrong state for this change")

// ErrRetentionExpired is returned by Restore when the registry's retention
// period has ended.
var ErrRetentionExpired = errors.New("registries: retention period has ended")

// ListFilter narrows List. Limit <= 0 means the default page size. An
// empty State lists active registries only.
type ListFilter struct {
	Ecosystem ecosystem.Ecosystem
	Kind      Kind
	State     State
	// UpstreamCredentialID keeps only the mirrors referencing this
	// credential.
	UpstreamCredentialID string
	Cursor               string
	Limit                int
}

// Page is one page of List results.
type Page struct {
	Records    []Registry
	NextCursor string
	HasMore    bool
}

// Update changes the mutable fields; nil leaves a field as is. There is no
// slug field: slugs are immutable.
type Update struct {
	DisplayName *string
	Settings    map[string]any
	// UpstreamURL applies to mirrors only.
	UpstreamURL          *string
	UpstreamCredentialID *string
	RetentionDays        *int
	// StrictMode applies to hosted registries only.
	StrictMode *bool
}

// Store persists registries. Every tenant-scoped method takes the tenant id
// and treats another tenant's registry as absent.
type Store interface {
	// Create validates the slug, inserts r (ID, Addressing, Hostname,
	// timestamps and State are filled in) and returns the stored row.
	// Concurrent creates of the same slug are safe: one wins, the rest get
	// ErrConflict. A hostname-addressed registry without a configured base
	// domain gets ErrBaseDomainNotConfigured. It applies no plan limit: it
	// is for the seed set and tests. Request handlers use CreateWithinLimit.
	Create(ctx context.Context, r Registry) (Registry, error)

	// CreateWithinLimit is Create that refuses with *planlimit.Error when the
	// tenant already holds limit active registries of r's kind, mirror or
	// hosted (0 = unlimited), serialised per tenant. It returns
	// planlimit.ErrBusy when the tenant's lock stays contended.
	CreateWithinLimit(ctx context.Context, r Registry, limit int) (Registry, error)

	// Get and GetBySlug find live (not removed) registries only, which is
	// what request resolution needs. GetAny also finds removed ones, for
	// the admin API.
	Get(ctx context.Context, tenantID, id string) (Registry, error)
	GetAny(ctx context.Context, tenantID, id string) (Registry, error)
	GetBySlug(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, slug string) (Registry, error)

	// GetByHostname resolves a hostname-addressed registry across all
	// tenants, for host-based request routing.
	GetByHostname(ctx context.Context, hostname string) (Registry, error)

	// FindBySlug and FindByHostname are GetBySlug and GetByHostname for
	// the Resolver: they also return removed and purged rows, so it can
	// tell a removed registry from an unknown one.
	FindBySlug(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, slug string) (Registry, error)
	FindByHostname(ctx context.Context, hostname string) (Registry, error)

	// ListSeedKeys returns the seed keys the tenant already holds a row
	// for, in any state: a removed default counts, so it is not recreated.
	ListSeedKeys(ctx context.Context, tenantID string) ([]string, error)

	List(ctx context.Context, tenantID string, filter ListFilter) (Page, error)

	// CountMirrors returns the tenant's active (not removed) mirror
	// registries, the count the upstream quota applies to.
	CountMirrors(ctx context.Context, tenantID string) (int, error)

	// CountActive returns the tenant's active registries of one kind.
	CountActive(ctx context.Context, tenantID string, kind Kind) (int, error)
	Update(ctx context.Context, tenantID, id string, u Update) (Registry, error)

	// Remove soft-deletes an active registry: state becomes removed and
	// the row (and its slug) is kept. ErrState if it is not active.
	Remove(ctx context.Context, tenantID, id string) (Registry, error)

	// Restore makes a removed registry active again. ErrState if it is not
	// removed; ErrRetentionExpired if now is past its retention period.
	// It applies no plan limit; request handlers use RestoreWithinLimit.
	Restore(ctx context.Context, tenantID, id string, now time.Time) (Registry, error)

	// RestoreWithinLimit is Restore that refuses with *planlimit.Error when
	// restoring would pass limit active registries of the same kind, mirror
	// or hosted (0 = unlimited). The limit is checked after the state and
	// retention checks, so a restore past retention is ErrRetentionExpired
	// even when the tenant is full.
	RestoreWithinLimit(ctx context.Context, tenantID, id string, now time.Time, limit int) (Registry, error)

	// MarkPurged records that a registry's content is being deleted for
	// good: removed becomes purged, which also blocks Restore. It is
	// idempotent for an already purged registry, so a purge whose content
	// delete failed can be retried. ErrState if the registry is active.
	MarkPurged(ctx context.Context, tenantID, id string) (Registry, error)

	// MarkContentDeleted records that the content delete of a purged
	// registry finished. Idempotent. ErrState if the registry is not
	// purged.
	MarkContentDeleted(ctx context.Context, tenantID, id string) (Registry, error)

	// ListPurgeDue is the retention job's work list, across all tenants:
	// removed registries whose retention ended at now and purged ones whose
	// content delete has not finished. At most limit registries come back,
	// in no particular order, so a registry that keeps failing cannot
	// starve the others.
	ListPurgeDue(ctx context.Context, now time.Time, limit int) ([]Registry, error)
}
