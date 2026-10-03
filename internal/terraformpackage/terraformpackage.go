// Package terraformpackage is the Terraform modules and providers published
// to a hosted Terraform registry. kurra is the origin for these: there is no
// upstream to defer to. Every module, provider and version belongs to one
// registry (internal/registries) of one tenant, so the same address in two
// hosted registries is two independent items.
//
// The module and provider registry protocols are read-only by spec
// (https://developer.hashicorp.com/terraform/internals/module-registry-protocol,
// https://developer.hashicorp.com/terraform/internals/provider-registry-protocol),
// so publishing goes through admin API endpoints. See docs/terraform/README.md.
//
// Versions are semantic versions. Build metadata is kept for display but
// ignored for identity: 1.0.0+a and 1.0.0+b are the same release, held under
// one canonical key (VersionKey).
package terraformpackage

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// ErrNotFound is returned by a Store lookup when the requested item doesn't
// exist (or isn't ready).
var ErrNotFound = errors.New("terraformpackage: not found")

// ErrVersionExists is returned by a publish when this release is already
// published: versions are immutable once published, so what a lock file pins
// can never change.
var ErrVersionExists = errors.New("terraformpackage: version already published")

// ErrVersionPending is returned by a publish when another upload of the same
// release holds the claim and has not finished.
var ErrVersionPending = errors.New("terraformpackage: another upload of this version is in progress")

// ErrVersionRemoved is returned by a publish when the release was removed (or
// purged) earlier: lock files may already pin it, so it is never published
// again.
var ErrVersionRemoved = errors.New("terraformpackage: version was removed and cannot be published again")

// ErrClaimLost is returned by a publish when its pending claim disappeared
// before the upload finished. Nothing was published.
var ErrClaimLost = errors.New("terraformpackage: the upload took too long and its claim expired")

// Version states. A version is pending while its upload is in flight (the row
// is the claim on the release), ready once published, removed after a soft
// removal and purged once its content is deleted. Readers see only ready
// versions.
const (
	StatePending = "pending"
	StateReady   = "ready"
	StateRemoved = "removed"
	StatePurged  = "purged"
)

// DisplayVersion is the spelling a version is shown in: as uploaded, without
// a leading "v" (tags are often v1.2.3, the registry protocols list 1.2.3).
func DisplayVersion(version string) string {
	return strings.TrimPrefix(strings.TrimSpace(version), "v")
}

// VersionKey returns the canonical key of a version
// (tombstones.CanonicalVersion): MAJOR.MINOR.PATCH[-PRERELEASE] without a
// leading "v" or build metadata.
func VersionKey(version string) (string, error) {
	return tombstones.CanonicalVersion(registries.Terraform, DisplayVersion(version))
}

// ModuleName is the tombstone and reservation name of a module.
func ModuleName(namespace, name, system string) string {
	return namespace + "/" + name + "/" + system
}

// ProviderName is the tombstone and reservation name of a provider.
func ProviderName(namespace, typ string) string { return namespace + "/" + typ }

// BlobPrefix is where a registry's Terraform objects live: content-addressed
// objects under the registry's storage prefix, so purging the registry
// deletes them.
func BlobPrefix(registryID string) string {
	return registries.StoragePrefix(registryID) + "terraform/blobs/sha256/"
}

// BlobKey is the object key of an archive, zip, SHA256SUMS or signature with
// the given sha256 (hex). A key is never rewritten with different bytes.
func BlobKey(registryID, sha256Hex string) string {
	return BlobPrefix(registryID) + sha256Hex
}

// NewPurgeHook is the hook that deletes the rows of a purged Terraform
// registry; register it with the registries purger.
func NewPurgeHook(modules Store, providers ProviderStore) registries.PurgeHook {
	return registries.NewPurgeHook(registries.Terraform, func(ctx context.Context, r registries.Registry) error {
		if _, err := modules.DeleteRegistryRows(ctx, r.TenantID, r.ID); err != nil {
			return err
		}
		_, err := providers.DeleteRegistryRows(ctx, r.TenantID, r.ID)
		return err
	})
}

// Package is one module of a registry.
type Package struct {
	ID         string
	TenantID   string
	RegistryID string
	Namespace  string
	Name       string
	System     string // target provider, e.g. "aws"
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// Version is one uploaded version of a Package.
type Version struct {
	ID string
	// Version is the version as first uploaded, without a leading "v".
	Version string
	// VersionKey is the canonical form of Version (VersionKey): a module holds
	// at most one version per key.
	VersionKey string
	// ContentDigest is the sha256 of the archive and the key of its blob
	// (BlobKey), always computed from the uploaded bytes.
	ContentDigest string
	SizeBytes     int64
	// PublishedBy is the user id of the uploading principal, if it has one.
	PublishedBy  string
	State        string
	PendingSince *time.Time
	RemovedAt    *time.Time
	RemovedBy    string
	CreatedAt    time.Time
	PublishedAt  time.Time
}

// Store persists the modules of hosted Terraform registries. Every method is
// scoped to one registry of one tenant; a registry id of another tenant finds
// nothing. Namespace, name and system are compared case-insensitively: callers
// pass them lowercase.
type Store interface {
	// ListVersions returns the module and its ready versions, oldest first,
	// and ErrNotFound if the module has no row or no ready version.
	ListVersions(ctx context.Context, tenantID, registryID, namespace, name, system string) (Package, []Version, error)

	// GetVersion returns the ready version with the canonical key
	// versionKey, or ErrNotFound.
	GetVersion(ctx context.Context, tenantID, registryID, namespace, name, system, versionKey string) (Version, error)

	// PublishVersion creates the module row if this is its first version, and
	// publishes v in three steps. It returns ErrVersionExists if the release
	// is published, ErrVersionPending if another upload holds its claim and
	// ErrVersionRemoved if it was removed or purged, without calling store.
	//
	// First a short transaction inserts v as a pending row: the unique key is
	// the claim, so a concurrent upload of the same release is refused at
	// once. Then, outside any transaction, store writes the archive. Then a
	// second short transaction turns the row ready. If store fails the claim
	// is deleted (store must clean up its own partial write). A crash leaves
	// a pending row.
	PublishVersion(ctx context.Context, tenantID, registryID, namespace, name, system string, v Version, store func(ctx context.Context) error) (Package, Version, error)

	// DeleteRegistryRows deletes every module and version row of the
	// registry, for a purged registry. It is idempotent.
	DeleteRegistryRows(ctx context.Context, tenantID, registryID string) (int, error)
}

// Provider is one provider (namespace/type) of a registry.
type Provider struct {
	ID         string
	TenantID   string
	RegistryID string
	Namespace  string
	Type       string
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// ProviderPackage is the zip of one platform of a provider version.
type ProviderPackage struct {
	OS       string
	Arch     string
	Filename string
	// SHA256 is the hex sha256 of the zip and the key of its blob (BlobKey).
	SHA256    string
	SizeBytes int64
}

// ProviderVersion is one published version of a Provider: its platform
// packages and the signed SHA256SUMS that covers them.
type ProviderVersion struct {
	ID string
	// Version is the version as first uploaded, without a leading "v".
	Version string
	// VersionKey is the canonical form of Version (VersionKey).
	VersionKey string
	// Protocols are the plugin protocol versions the provider speaks, such as
	// "5.0" or "6.0".
	Protocols []string
	// ShasumsDigest and ShasumsSize describe the SHA256SUMS file; its blob
	// key is BlobKey of the digest. SignatureDigest is the binary detached
	// signature's digest.
	ShasumsDigest   string
	ShasumsSize     int64
	SignatureDigest string
	// SigningKeyID is the registered key (internal/signingkeys) the
	// signature verified against at upload.
	SigningKeyID string
	Packages     []ProviderPackage
	PublishedBy  string
	State        string
	PendingSince *time.Time
	RemovedAt    *time.Time
	RemovedBy    string
	CreatedAt    time.Time
	PublishedAt  time.Time
}

// Package returns the platform's package, if the version has one.
func (v ProviderVersion) Package(os, arch string) (ProviderPackage, bool) {
	for _, p := range v.Packages {
		if p.OS == os && p.Arch == arch {
			return p, true
		}
	}
	return ProviderPackage{}, false
}

// ProviderStore persists the providers of hosted Terraform registries, with
// the same scoping and claim rules as Store.
type ProviderStore interface {
	// ListProviderVersions returns the provider and its ready versions with
	// their packages, oldest first, and ErrNotFound if there is none.
	ListProviderVersions(ctx context.Context, tenantID, registryID, namespace, typ string) (Provider, []ProviderVersion, error)

	// GetProviderVersion returns the ready version with the canonical key
	// versionKey, with its packages, or ErrNotFound.
	GetProviderVersion(ctx context.Context, tenantID, registryID, namespace, typ, versionKey string) (ProviderVersion, error)

	// PublishProviderVersion publishes v (with its packages) as Store
	// publishes a module version: claim, then store writes every blob, then
	// the version turns ready.
	PublishProviderVersion(ctx context.Context, tenantID, registryID, namespace, typ string, v ProviderVersion, store func(ctx context.Context) error) (Provider, ProviderVersion, error)

	// DeleteRegistryRows deletes every provider and version row of the
	// registry, for a purged registry. It is idempotent.
	DeleteRegistryRows(ctx context.Context, tenantID, registryID string) (int, error)
}
