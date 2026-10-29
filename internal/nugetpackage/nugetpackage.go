// Package nugetpackage is the packages pushed to a hosted NuGet registry.
// kurra is the origin for these: there is no upstream to defer to. Every
// package and version belongs to one registry (internal/registries) of one
// tenant, so the same package id in two hosted registries is two independent
// packages. See docs/nuget/README.md.
package nugetpackage

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// ErrNotFound is returned by a Store lookup when the requested package or
// version doesn't exist (or isn't ready).
var ErrNotFound = errors.New("nugetpackage: not found")

// ErrVersionExists is returned by PublishVersion when this version, or
// another spelling of it (1.0 and 1.0.0 are one version), is already pushed.
// Versions are immutable once pushed, as on nuget.org.
var ErrVersionExists = errors.New("nugetpackage: version already pushed")

// ErrVersionPending is returned by PublishVersion when another push of the
// same version holds the claim and has not finished.
var ErrVersionPending = errors.New("nugetpackage: another push of this version is in progress")

// ErrVersionRemoved is returned by PublishVersion when the version was
// removed (or purged) earlier: lockfiles may already pin it, so the same id
// and version is never pushed again.
var ErrVersionRemoved = errors.New("nugetpackage: version was removed and cannot be pushed again")

// ErrClaimLost is returned by PublishVersion when the push's pending claim
// disappeared before the push finished. Nothing was published.
var ErrClaimLost = errors.New("nugetpackage: the push took too long and its claim expired")

// ErrUnsupportedID is returned by ValidateID for an id that is a legal NuGet
// id on nuget.org but not one kurra accepts: it has a character outside
// ASCII, or is longer than MaxIDLen.
var ErrUnsupportedID = errors.New("nugetpackage: unsupported package id")

// ErrInvalidID is returned by ValidateID for an id no NuGet feed accepts.
var ErrInvalidID = errors.New("nugetpackage: invalid package id")

// ErrNotRemoved is returned by a restore or purge of a version that is still
// published: only removed content can be restored or purged.
var ErrNotRemoved = errors.New("nugetpackage: version is not removed")

// ErrPurged is returned by a restore of a purged version: its content is
// deleted.
var ErrPurged = errors.New("nugetpackage: version was purged")

// ErrRetentionEnded is returned by a restore of a version removed longer ago
// than the registry's retention period.
var ErrRetentionEnded = errors.New("nugetpackage: the retention period of the removed version has ended")

// Version states. A version is pending while its push is in flight (the row
// is the claim on the version), ready once published, removed after a soft
// removal and purged once its content is deleted. Downloads, registration
// and search serve only ready versions.
const (
	StatePending = "pending"
	StateReady   = "ready"
	StateRemoved = "removed"
	StatePurged  = "purged"
)

// MaxIDLen is the longest package id accepted, as on nuget.org.
const MaxIDLen = 100

// idRE is NuGet's id grammar with ASCII-only word characters: words of
// letters, digits and '_' separated by single '.' or '-'.
// https://github.com/NuGet/NuGet.Client/blob/dev/src/NuGet.Core/NuGet.Packaging/PackageCreation/Utility/PackageIdValidator.cs
var idRE = regexp.MustCompile(`^[A-Za-z0-9_]+(?:[.-][A-Za-z0-9_]+)*$`)

// unicodeIDRE is the grammar with Unicode word characters, which tells an id
// kurra does not support from one nobody accepts.
var unicodeIDRE = regexp.MustCompile(`^[\p{L}\p{N}\p{Mn}\p{Mc}\p{Pc}]+(?:[.-][\p{L}\p{N}\p{Mn}\p{Mc}\p{Pc}]+)*$`)

// ValidateID reports why id is not a package id kurra accepts. An id that
// NuGet allows but that has non-ASCII characters, or is too long, wraps
// ErrUnsupportedID; anything else wraps ErrInvalidID.
func ValidateID(id string) error {
	unsupported := func() error {
		return fmt.Errorf("%w: package id %q is not supported: kurra accepts ASCII package ids only (letters, digits, '_', separated by '.' or '-', max %d characters)", ErrUnsupportedID, truncate(id), MaxIDLen)
	}
	switch {
	case id == "":
		return fmt.Errorf("%w: the package id is empty", ErrInvalidID)
	case idRE.MatchString(id):
		if len(id) > MaxIDLen {
			return unsupported()
		}
		return nil
	case unicodeIDRE.MatchString(id):
		return unsupported()
	}
	return fmt.Errorf("%w: package id %q is not valid: use letters, digits and '_', separated by '.' or '-'", ErrInvalidID, truncate(id))
}

func truncate(s string) string {
	if len(s) > 120 {
		return s[:120] + "..."
	}
	return s
}

// IDKey is the form package ids compare under: lowercase. ValidateID ids are
// ASCII, so this equals .NET's ToLowerInvariant.
func IDKey(id string) string {
	return strings.ToLower(id)
}

// ParseVersion checks version and returns its canonical key
// (tombstones.CanonicalVersion): "1.0", "1.0.0" and "1.0.0.0" share one key,
// labels are lowercased and build metadata is dropped. Flat-container URLs
// spell versions this way.
func ParseVersion(version string) (string, error) {
	return tombstones.CanonicalVersion(ecosystem.NuGet, version)
}

var semver2LabelRE = regexp.MustCompile(`^[^-+]*(?:-([^+]*))?(\+.*)?$`)

// IsSemVer2Version reports whether version needs SemVer 2.0.0: a release
// label with dot-separated identifiers, or build metadata.
// https://learn.microsoft.com/nuget/concepts/package-versioning
func IsSemVer2Version(version string) bool {
	m := semver2LabelRE.FindStringSubmatch(strings.TrimSpace(version))
	if m == nil {
		return false
	}
	return strings.Contains(m[1], ".") || m[2] != ""
}

// IsSemVer2 reports whether a package is SemVer 2.0.0: its own version is,
// or any bound of a dependency version range is.
func IsSemVer2(version string, groups []DependencyGroup) bool {
	if IsSemVer2Version(version) {
		return true
	}
	for _, g := range groups {
		for _, d := range g.Dependencies {
			for _, bound := range strings.FieldsFunc(d.Range, func(r rune) bool { return strings.ContainsRune("[](),", r) }) {
				if IsSemVer2Version(bound) {
					return true
				}
			}
		}
	}
	return false
}

// CompareKeys orders two canonical version keys by NuGet's precedence: the
// numeric parts, then a release before any prerelease label, then the label's
// dot-separated identifiers (numbers numerically and below text).
func CompareKeys(a, b string) int {
	coreA, preA, _ := strings.Cut(a, "-")
	coreB, preB, _ := strings.Cut(b, "-")
	pa, pb := strings.Split(coreA, "."), strings.Split(coreB, ".")
	for i := 0; i < 4; i++ {
		if c := compareDigits(part(pa, i), part(pb, i)); c != 0 {
			return c
		}
	}
	switch {
	case preA == "" && preB == "":
		return 0
	case preA == "":
		return 1
	case preB == "":
		return -1
	}
	ia, ib := strings.Split(preA, "."), strings.Split(preB, ".")
	for i := 0; i < len(ia) && i < len(ib); i++ {
		if c := compareIdentifier(ia[i], ib[i]); c != 0 {
			return c
		}
	}
	return compareInt(len(ia), len(ib))
}

func part(parts []string, i int) string {
	if i < len(parts) {
		return parts[i]
	}
	return "0"
}

func compareInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// compareDigits compares two strings of digits numerically, whatever their
// length.
func compareDigits(a, b string) int {
	a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
	if c := compareInt(len(a), len(b)); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

func isDigits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// compareIdentifier compares two prerelease identifiers: both numeric
// numerically, a number below text, text by ordinal.
func compareIdentifier(a, b string) int {
	switch da, db := isDigits(a), isDigits(b); {
	case da && db:
		return compareDigits(a, b)
	case da:
		return -1
	case db:
		return 1
	}
	return strings.Compare(a, b)
}

// BlobPrefix is where a registry's package files live: content-addressed
// objects under the registry's storage prefix, so purging the registry
// deletes them.
func BlobPrefix(registryID string) string {
	return registries.StoragePrefix(registryID) + "nuget/blobs/sha256/"
}

// BlobKey is the object key of a .nupkg with the given sha256 (hex). A key is
// never rewritten with different bytes.
func BlobKey(registryID, sha256Hex string) string {
	return BlobPrefix(registryID) + sha256Hex
}

// NewPurgeHook is the hook that deletes the packages and versions of a purged
// NuGet registry; register it with the registries purger.
func NewPurgeHook(s Store) registries.PurgeHook {
	return registries.NewPurgeHook(ecosystem.NuGet, func(ctx context.Context, r registries.Registry) error {
		_, err := s.DeleteRegistryRows(ctx, r.TenantID, r.ID)
		return err
	})
}

// Dependency is one dependency of a dependency group, as the .nuspec writes
// it.
type Dependency struct {
	ID      string `json:"id"`
	Range   string `json:"range,omitempty"`
	Include string `json:"include,omitempty"`
	Exclude string `json:"exclude,omitempty"`
}

// DependencyGroup is the dependencies of one target framework; an empty
// TargetFramework is the group of dependencies that apply to every
// framework.
type DependencyGroup struct {
	TargetFramework string       `json:"targetFramework,omitempty"`
	Dependencies    []Dependency `json:"dependencies,omitempty"`
}

// PackageType is one entry of a .nuspec's <packageTypes>.
type PackageType struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
}

// DefaultPackageType is the type of a package that declares none.
const DefaultPackageType = "Dependency"

// Metadata is the part of a .nuspec that registration and search serve,
// parsed when the package is pushed so a read never opens the .nupkg.
type Metadata struct {
	Title                    string            `json:"title,omitempty"`
	Authors                  string            `json:"authors,omitempty"`
	Owners                   string            `json:"owners,omitempty"`
	Description              string            `json:"description,omitempty"`
	Summary                  string            `json:"summary,omitempty"`
	ReleaseNotes             string            `json:"releaseNotes,omitempty"`
	Copyright                string            `json:"copyright,omitempty"`
	Language                 string            `json:"language,omitempty"`
	ProjectURL               string            `json:"projectUrl,omitempty"`
	IconURL                  string            `json:"iconUrl,omitempty"`
	Icon                     string            `json:"icon,omitempty"`
	LicenseURL               string            `json:"licenseUrl,omitempty"`
	License                  string            `json:"license,omitempty"`
	LicenseType              string            `json:"licenseType,omitempty"`
	RequireLicenseAcceptance bool              `json:"requireLicenseAcceptance,omitempty"`
	DevelopmentDependency    bool              `json:"developmentDependency,omitempty"`
	Tags                     string            `json:"tags,omitempty"`
	MinClientVersion         string            `json:"minClientVersion,omitempty"`
	PackageTypes             []PackageType     `json:"packageTypes,omitempty"`
	DependencyGroups         []DependencyGroup `json:"dependencyGroups,omitempty"`
	RepositoryType           string            `json:"repositoryType,omitempty"`
	RepositoryURL            string            `json:"repositoryUrl,omitempty"`
}

// Types returns the package types, DefaultPackageType when none is declared.
func (m Metadata) Types() []PackageType {
	if len(m.PackageTypes) == 0 {
		return []PackageType{{Name: DefaultPackageType}}
	}
	return m.PackageTypes
}

// Package is one package of a registry.
type Package struct {
	ID         string
	TenantID   string
	RegistryID string
	// Key is the lowercase id lookups use; DisplayID is the spelling of the
	// first push.
	Key       string
	DisplayID string
	// Revision counts the changes to the package and its versions that a
	// document built from them shows: a push, a list or unlist, a
	// deprecation. UpdatedAt moves forward with it.
	Revision  int64
	CreatedAt time.Time
	UpdatedAt time.Time
}

// DeprecationReasons are the reasons a version can be deprecated for, as
// registration reports them.
// https://learn.microsoft.com/nuget/api/registration-base-url-resource#package-deprecation
var DeprecationReasons = []string{"Legacy", "CriticalBugs", "Other"}

// ErrInvalidDeprecation is returned by Deprecation.Validate.
var ErrInvalidDeprecation = errors.New("nugetpackage: invalid deprecation")

// Deprecation marks a version deprecated: `dotnet list package --deprecated`
// and Visual Studio show it, and the version stays listed and downloadable.
type Deprecation struct {
	// Reasons are one or more of DeprecationReasons.
	Reasons []string `json:"reasons"`
	// Message is free text shown with the deprecation.
	Message string `json:"message,omitempty"`
	// AlternateID and AlternateRange name the package to use instead and
	// the versions of it, as a NuGet version range.
	AlternateID    string `json:"alternateId,omitempty"`
	AlternateRange string `json:"alternateRange,omitempty"`
}

// Validate checks the deprecation and returns it normalised: reasons in the
// canonical spelling without repeats.
func (d Deprecation) Validate() (Deprecation, error) {
	if len(d.Reasons) == 0 {
		return d, fmt.Errorf("%w: at least one reason is required (one of %s)", ErrInvalidDeprecation, strings.Join(DeprecationReasons, ", "))
	}
	var reasons []string
	for _, r := range d.Reasons {
		canonical := ""
		for _, known := range DeprecationReasons {
			if strings.EqualFold(r, known) {
				canonical = known
			}
		}
		if canonical == "" {
			return d, fmt.Errorf("%w: reason %q is not one of %s", ErrInvalidDeprecation, truncate(r), strings.Join(DeprecationReasons, ", "))
		}
		if !slices.Contains(reasons, canonical) {
			reasons = append(reasons, canonical)
		}
	}
	d.Reasons = reasons
	if len(d.Message) > MaxDeprecationMessageLen {
		return d, fmt.Errorf("%w: the message is longer than %d characters", ErrInvalidDeprecation, MaxDeprecationMessageLen)
	}
	if d.AlternateID != "" {
		if err := ValidateID(d.AlternateID); err != nil {
			return d, fmt.Errorf("%w: alternate package: %v", ErrInvalidDeprecation, err)
		}
	}
	if d.AlternateID == "" && d.AlternateRange != "" {
		return d, fmt.Errorf("%w: an alternate range needs an alternate package id", ErrInvalidDeprecation)
	}
	if len(d.AlternateRange) > 100 {
		return d, fmt.Errorf("%w: the alternate range is too long", ErrInvalidDeprecation)
	}
	return d, nil
}

// MaxDeprecationMessageLen bounds a deprecation message, in bytes.
const MaxDeprecationMessageLen = 4096

// Version is one pushed version of a package.
type Version struct {
	ID string
	// Version is the version as the .nuspec spells it; VersionKey is its
	// canonical form (ParseVersion), what URLs carry and what a package holds
	// at most one of.
	Version    string
	VersionKey string
	IsSemVer2  bool
	// Listed is false for an unlisted version: still downloadable by exact
	// version, but not in search.
	Listed    bool
	NuspecXML string
	Metadata  Metadata
	// ContentDigest is the sha256 (hex) of the .nupkg and the key of its blob
	// (BlobKey); PackageHash is its sha512, base64. Both are computed from the
	// pushed bytes.
	ContentDigest string
	PackageHash   string
	SizeBytes     int64
	// PublishedBy is the user id of the pushing principal, if it has one.
	PublishedBy string
	// Deprecation is set while the version is deprecated; nil otherwise.
	Deprecation  *Deprecation
	State        string
	PendingSince *time.Time
	RemovedAt    *time.Time
	RemovedBy    string
	// CreatedAt is when the push claimed the version, PublishedAt when it
	// became ready: the time registration reports.
	CreatedAt   time.Time
	PublishedAt time.Time
}

// Filename is the .nupkg filename the flat container serves the version
// under: the lowercase id and the canonical version.
func (v Version) Filename(idKey string) string {
	return idKey + "." + v.VersionKey + ".nupkg"
}

// NamedVersion pairs a Version with its package.
type NamedVersion struct {
	Key       string // lowercase package id
	DisplayID string
	Version
}

// SearchQuery is what the search and autocomplete services ask of a
// registry's packages.
type SearchQuery struct {
	// Q is split on whitespace and every word must occur (case-insensitively)
	// in a package's id, or in the title or tags of one of its listed
	// versions; an empty Q matches every package.
	Q string
	// Prerelease keeps prerelease versions and SemVer2 SemVer 2.0.0 ones;
	// PackageType, when set, keeps only versions of that package type. A
	// package matches when the query keeps one of its listed versions.
	Prerelease  bool
	SemVer2     bool
	PackageType string
	// Skip and Take page the matching packages, in id order.
	Skip, Take int
	// IDsOnly leaves the versions of each hit out.
	IDsOnly bool
}

// Keeps reports whether the query keeps the version v.
func (q SearchQuery) Keeps(v Version) bool {
	if !q.Prerelease && strings.Contains(v.VersionKey, "-") {
		return false
	}
	if !q.SemVer2 && v.IsSemVer2 {
		return false
	}
	if q.PackageType != "" {
		for _, t := range v.Metadata.Types() {
			if strings.EqualFold(t.Name, q.PackageType) {
				return true
			}
		}
		return false
	}
	return true
}

// SearchHit is one package a search matched.
type SearchHit struct {
	Key       string // lowercase package id
	DisplayID string
	// Versions are the canonical keys of the versions the query keeps, in
	// version order (CompareKeys), and Latest is the last of them. Both are
	// empty with SearchQuery.IDsOnly.
	Versions []string
	Latest   Version
}

// SearchPage is one page of a search: its hits, and how many packages
// matched in all.
type SearchPage struct {
	Total int
	Hits  []SearchHit
}

// PendingClaim is a version row still pending, as the reaper lists it.
type PendingClaim struct {
	ID         string
	TenantID   string
	RegistryID string
	// PackageID is the package's lowercase id.
	PackageID string
	Version   string
	// Digest is the sha256 of the .nupkg the claim would have stored.
	Digest string
	Since  time.Time
}

// Store persists the packages of hosted NuGet registries. Every method is
// scoped to one registry of one tenant; a registry id of another tenant finds
// nothing.
type Store interface {
	// GetPackage returns the package row alone, so a conditional request can
	// be answered from its revision. ErrNotFound if there is no row; the
	// package may have no ready version.
	GetPackage(ctx context.Context, tenantID, registryID, id string) (Package, error)

	// ListVersions returns the package and its ready versions, listed or not,
	// in no particular order, and ErrNotFound if the package has no row or no
	// ready version. Pending versions are not listed.
	ListVersions(ctx context.Context, tenantID, registryID, id string) (Package, []Version, error)

	// GetVersion returns the ready version of id whose canonical key equals
	// that of version (any spelling), listed or not. ErrNotFound if there is
	// none or version is not a NuGet version.
	GetVersion(ctx context.Context, tenantID, registryID, id, version string) (Package, Version, error)

	// Search returns one page of the registry's packages matching q, in id
	// order, and how many match in all. Only ready, listed versions count.
	// The rows it reads are bounded by the page, not by the registry.
	Search(ctx context.Context, tenantID, registryID string, q SearchQuery) (SearchPage, error)

	// PublishVersion creates the package row if this is its first version,
	// and publishes v in three steps. It returns ErrVersionExists if the
	// version (or another spelling of it) is published, ErrVersionPending if
	// another push holds its claim and ErrVersionRemoved if it was removed or
	// purged, without calling store.
	//
	// First a short transaction inserts v as a pending row: the unique key is
	// the claim, so a concurrent push of the same version is refused at once.
	// Then, outside any transaction, store writes the .nupkg. Then a second
	// short transaction turns the row ready. If store fails the claim is
	// deleted (store must clean up its own partial write). A crash leaves a
	// pending row.
	PublishVersion(ctx context.Context, tenantID, registryID, id string, v Version, store func(ctx context.Context) error) (Package, Version, error)

	// SetListed sets the listed flag of the ready version of id whose
	// canonical key equals that of version. changed is false, and the
	// package's revision stays, when the flag already had that value.
	// ErrNotFound if there is no such version.
	SetListed(ctx context.Context, tenantID, registryID, id, version string, listed bool) (v Version, changed bool, err error)

	// SetDeprecation sets the deprecation of the ready version of id whose
	// canonical key equals that of version, or clears it when d is nil.
	// changed is false, and the revision stays, when the version already had
	// exactly that deprecation. ErrNotFound if there is no such version.
	SetDeprecation(ctx context.Context, tenantID, registryID, id, version string, d *Deprecation) (v Version, changed bool, err error)

	// RemoveVersion soft-removes the ready version of id whose canonical key
	// equals that of version, listed or not. The row turns removed and a
	// permanent removed tombstone is written on the id and canonical version in
	// the same transaction, so the same version is never pushed again under
	// any spelling. The .nupkg is kept. ErrNotFound if the package or a ready
	// version does not exist, which includes one removed already.
	RemoveVersion(ctx context.Context, tenantID, registryID, id, version, by, reason string) (Package, Version, error)

	// RemovePackage removes every ready version of the package as
	// RemoveVersion does each. The package row stays, so the id remains the
	// registry's. ErrNotFound if the package has no ready version.
	RemovePackage(ctx context.Context, tenantID, registryID, id, by, reason string) (Package, []Version, error)

	// RestoreVersion returns a removed version to ready and clears its removed
	// tombstone. The version must have been removed after notBefore
	// (registries.RestoreCutoff): ErrRetentionEnded otherwise, ErrPurged for a
	// purged version and ErrNotRemoved for one that is not removed.
	RestoreVersion(ctx context.Context, tenantID, registryID, id, version string, notBefore time.Time) (Package, Version, error)

	// PurgeVersion marks the removed version purged, keeps a permanent purged
	// tombstone and has deleteBlobs delete the content (object keys within the
	// registry's prefix) no other version row still references. PurgePackage
	// does it for every removed version of the package and refuses
	// (ErrNotRemoved) while one is still published. Purging purged content
	// repeats the delete, so a purge whose delete failed can be called again.
	// The delete runs under a lock a push's claim also takes, so a push cannot
	// claim content that is being deleted. ErrNotRemoved for a published
	// version, ErrNotFound if there is none.
	PurgeVersion(ctx context.Context, tenantID, registryID, id, version, by string, deleteBlobs func(ctx context.Context, keys []string) error) (Package, Version, error)
	PurgePackage(ctx context.Context, tenantID, registryID, id, by string, deleteBlobs func(ctx context.Context, keys []string) error) (Package, []Version, error)

	// ListStalePending returns the pending claims older than cutoff, oldest
	// first. ReapPending deletes one of them, and its package row when nothing
	// else is left in it, plus the content no other version references; it
	// reports false when the claim was no longer pending or stale. It never
	// touches a ready, removed or purged row.
	ListStalePending(ctx context.Context, cutoff time.Time, limit int) ([]PendingClaim, error)
	ReapPending(ctx context.Context, claim PendingClaim, cutoff time.Time, deleteBlobs func(ctx context.Context, keys []string) error) (bool, error)

	// AllVersionsPurged reports whether every version of the package id, in
	// every hosted NuGet registry of the tenant, is purged (true also when
	// there is none).
	AllVersionsPurged(ctx context.Context, tenantID, id string) (bool, error)

	// FindHostedName returns a package whose id key (IDKey) matches one of
	// globs ("*" is any run of characters) in a hosted registry of the
	// tenant's organisation other than excludeRegistryID, which may be
	// another tenant's. A package with nothing but purged versions no longer
	// holds its id. It backs the rule that a reservation cannot cover an id
	// another hosted registry already holds.
	// The scope bounds which tenants are searched (see reservations.NameScope).
	FindHostedName(ctx context.Context, scope reservations.NameScope, tenantID string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error)

	// DeleteRegistryRows deletes every package and version row of the
	// registry, for a purged registry. It is idempotent.
	DeleteRegistryRows(ctx context.Context, tenantID, registryID string) (int, error)
}
