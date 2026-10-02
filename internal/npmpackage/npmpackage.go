// Package npmpackage is the npm packages published to a hosted npm registry.
// kurra is the origin for these: there is no upstream to defer to. Every
// package and version belongs to one registry (internal/registries) of one
// tenant, so the same package name in two hosted registries is two
// independent packages. See docs/npm/README.md.
package npmpackage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// ErrNotFound is returned by a Store lookup when the requested package or
// version doesn't exist.
var ErrNotFound = errors.New("npmpackage: not found")

// ErrVersionExists is returned by PublishVersion when this exact
// (name, version) is already published — npm packages are immutable
// per-version once published; a client must unpublish first (or bump the
// version), matching registry.npmjs.org's own "cannot publish over a
// previously published version" behavior.
var ErrVersionExists = errors.New("npmpackage: version already published")

// ErrRevConflict is returned by a write that carries the revision the client
// last read when the package has changed since. Nothing was written.
var ErrRevConflict = errors.New("npmpackage: package changed since the given revision")

// ErrInvalidDistTag is returned when a write would point a dist-tag at a
// version the package does not have. Nothing was written.
var ErrInvalidDistTag = errors.New("npmpackage: dist-tag points at a version that is not published")

// RevString is the "_rev" clients see for pkg: the stored revision, a dash
// and a digest of the package id and revision, the shape npm registries have
// always used. Only the number is meaningful; ParseRev reads it back.
func RevString(pkg Package) string {
	sum := sha256.Sum256([]byte(pkg.ID + ":" + strconv.FormatInt(pkg.Rev, 10)))
	return strconv.FormatInt(pkg.Rev, 10) + "-" + hex.EncodeToString(sum[:16])
}

// ParseRev returns the revision number of a "_rev" string. ok is false when
// s does not start with a positive number followed by a dash.
func ParseRev(s string) (rev int64, ok bool) {
	num, _, found := strings.Cut(s, "-")
	if !found {
		return 0, false
	}
	n, err := strconv.ParseInt(num, 10, 64)
	if err != nil || n < 1 {
		return 0, false
	}
	return n, true
}

// ErrVersionRemoved is returned by PublishVersion when the version was
// removed (or purged) earlier: lockfiles may already pin it, so the same
// name and version is never published again.
var ErrVersionRemoved = errors.New("npmpackage: version was removed and cannot be published again")

// ErrClaimLost is returned by PublishVersion when the publish's pending
// claim was reaped before the publish finished. Nothing was published.
var ErrClaimLost = errors.New("npmpackage: the publish took too long and its claim expired")

// ErrNotRemoved is returned by RestoreVersion and the purge methods for a
// version that is not in the state the operation needs (restoring a ready
// version, purging one that is still ready).
var ErrNotRemoved = errors.New("npmpackage: version is not removed")

// ErrPurged is returned by RestoreVersion for a version whose content has
// been purged.
var ErrPurged = errors.New("npmpackage: version was purged")

// ErrRetentionEnded is returned by RestoreVersion for a version removed
// before the retention cutoff.
var ErrRetentionEnded = errors.New("npmpackage: the retention period of the removed version has ended")

// Version states. A version is pending while its publish is in flight (the
// row is the claim on the name and version), ready once published, removed
// after a soft removal (restorable until retention ends, content kept) and
// purged once its tarball is deleted.
const (
	StatePending = "pending"
	StateReady   = "ready"
	StateRemoved = "removed"
	StatePurged  = "purged"
)

// TarballFilename mirrors registry.npmjs.org's own convention: the scope, if
// any, is dropped from the filename itself (only the URL path carries it):
// "@myorg/foo" version "1.0.0" is "foo-1.0.0.tgz".
func TarballFilename(name, version string) string {
	return unscoped(name) + "-" + version + ".tgz"
}

// VersionFromTarball is the inverse of TarballFilename: the version a
// tarball file name of package name asks for.
func VersionFromTarball(name, file string) (version string, ok bool) {
	rest, found := strings.CutPrefix(file, unscoped(name)+"-")
	if !found {
		return "", false
	}
	version, found = strings.CutSuffix(rest, ".tgz")
	return version, found && version != ""
}

func unscoped(name string) string {
	if i := strings.LastIndex(name, "/"); i >= 0 {
		return name[i+1:]
	}
	return name
}

// TarballKey is where the tarball of a version lives in the tenant's
// bucket: under the registry's storage prefix, so purging the registry
// deletes it.
func TarballKey(registryID, name, version string) string {
	return registries.StoragePrefix(registryID) + "npm/" + name + "/" + TarballFilename(name, version)
}

// LatestVersion returns the version a "latest" dist-tag should point at: the
// highest stable version, or the highest prerelease when there is no stable
// one. It is "" when versions has none that parse as semantic versions.
func LatestVersion(versions []string) string {
	var best, bestPre *semver.Version
	for _, s := range versions {
		v, err := semver.NewVersion(s)
		if err != nil {
			continue
		}
		slot := &best
		if v.Prerelease() != "" {
			slot = &bestPre
		}
		if *slot == nil || v.GreaterThan(*slot) {
			*slot = v
		}
	}
	for _, v := range []*semver.Version{best, bestPre} {
		if v != nil {
			return v.Original()
		}
	}
	return ""
}

// NewPurgeHook is the hook that deletes the packages and versions of a
// purged npm registry; register it with the registries purger.
func NewPurgeHook(s Store) registries.PurgeHook {
	return registries.NewPurgeHook(registries.NPM, func(ctx context.Context, r registries.Registry) error {
		_, err := s.DeleteRegistryRows(ctx, r.TenantID, r.ID)
		return err
	})
}

// TagsAfterRemoval is the package's dist-tags once the versions in removed
// are gone and remaining are what is left: the tags the client sent
// (explicit; each must point at a remaining version, else ErrInvalidDistTag)
// or, without any, the current tags minus those pointing at a removed
// version. "latest" is recomputed (LatestVersion) when it pointed at a
// removed version and has no replacement.
func TagsAfterRemoval(current map[string]string, removed map[string]bool, remaining []string, explicit map[string]string) (map[string]string, error) {
	var tags map[string]string
	if explicit != nil {
		have := make(map[string]bool, len(remaining))
		for _, v := range remaining {
			have[v] = true
		}
		for _, target := range explicit {
			if !have[target] {
				return nil, ErrInvalidDistTag
			}
		}
		tags = maps.Clone(explicit)
	} else {
		tags = make(map[string]string, len(current))
		for tag, target := range current {
			if !removed[target] {
				tags[tag] = target
			}
		}
	}
	if _, ok := tags["latest"]; !ok && removed[current["latest"]] {
		if latest := LatestVersion(remaining); latest != "" {
			tags["latest"] = latest
		}
	}
	return tags, nil
}

// IsStable reports whether version is a semantic version without a
// prerelease part.
func IsStable(version string) bool {
	v, err := semver.NewVersion(version)
	return err == nil && v.Prerelease() == ""
}

// Removal describes a soft removal: who did it and what it was checked
// against.
type Removal struct {
	// By is the actor recorded on the version and its tombstone.
	By string
	// Reason is recorded on the tombstone.
	Reason string
	// Rev, when positive, is the compare-and-swap revision of a client write
	// (ErrRevConflict, nothing written, when it is not current). Zero skips
	// the check, as an administrator's removal does.
	Rev int64
	// DistTags, when non-nil, replace the package's dist-tags and must each
	// point at a version that remains (ErrInvalidDistTag, nothing written);
	// nil drops the tags that pointed at the removed version.
	DistTags map[string]string
}

// PendingClaim is a version row left pending by a publish.
type PendingClaim struct {
	ID         string
	TenantID   string
	RegistryID string
	Name       string
	Version    string
	Since      time.Time
}

// Package is one published npm package of a registry — the unversioned half
// (name + dist-tags); Version holds everything per-version.
type Package struct {
	ID         string
	TenantID   string
	RegistryID string
	Name       string
	DistTags   map[string]string // e.g. {"latest": "1.2.0", "next": "2.0.0-beta.1"}
	// Rev counts the writes to the package and its versions: 1 when the
	// package is created, plus one for every later write.
	Rev       int64
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Version is one published version of a Package.
type Version struct {
	ID      string
	Version string
	// VersionKey is the canonical form of Version (tombstones.CanonicalVersion):
	// two spellings of one version, such as "1.0.0" and "v1.0.0", share it,
	// and a package holds at most one version per key.
	VersionKey string
	// Manifest is the version's manifest object as the publish payload
	// sent it, minus "dist" — dist is always derived server-side from the
	// actual stored tarball bytes (ContentDigest/Shasum/Integrity below),
	// never trusted from the client: a manifest GET can't be made to
	// point npm install at bytes kurra never verified.
	Manifest map[string]any
	// ContentDigest is the tarball's sha256.
	ContentDigest string
	Shasum        string // sha1 hex — npm's legacy dist.shasum
	Integrity     string // sha512 SRI ("sha512-...") — npm's dist.integrity
	SizeBytes     int64
	Deprecated    string // deprecation message; "" = not deprecated
	// PublishedBy is the user id of the publishing principal, if it has one.
	PublishedBy  string
	State        string
	PendingSince *time.Time
	RemovedAt    *time.Time
	RemovedBy    string
	CreatedAt    time.Time
}

// Store persists the npm packages of hosted registries. Every method is
// scoped to one registry of one tenant; a registry id of another tenant
// finds nothing.
type Store interface {
	// GetPackage returns ErrNotFound if the registry has no package named
	// name.
	GetPackage(ctx context.Context, tenantID, registryID, name string) (Package, error)

	// HostedNames reports which of names the tenant has a package row for in
	// any of its hosted registries.
	HostedNames(ctx context.Context, tenantID string, names []string) (map[string]bool, error)

	// PublishVersion creates the package row if this is its first
	// version, and publishes v in three steps. Returns ErrVersionExists if
	// (name, v.Version) or another spelling of the same version is already
	// published or being published, and ErrVersionRemoved if it was removed
	// or purged, without calling store.
	//
	// First a short transaction inserts v as a pending row: the unique key
	// is the claim, so a concurrent publish of the same version gets
	// ErrVersionExists at once. Then, outside any transaction, store writes
	// the tarball. Then a second short transaction turns the row ready and
	// bumps the package's revision. If store fails the claim is deleted
	// (store must clean up its own partial write). A crash, or a failure
	// of the last step, leaves a pending row and possibly a tarball for
	// ReapPending to remove once the claim is stale.
	//
	// distTags are merged into the package's dist-tags in the last step; a
	// tag pointing at a version that is neither v nor ready fails the whole
	// publish with ErrInvalidDistTag, checked before store runs and again
	// at the end. Publishing carries no revision, so it never conflicts on
	// one.
	PublishVersion(ctx context.Context, tenantID, registryID, name string, v Version, distTags map[string]string, store func(ctx context.Context) error) (Package, Version, error)

	// GetVersion returns the ready version spelled exactly version, and
	// ErrNotFound for any other state or a version that doesn't exist.
	GetVersion(ctx context.Context, tenantID, registryID, name, version string) (Version, error)

	// ListVersions returns the ready versions of the package, oldest first,
	// and ErrNotFound if the package itself doesn't exist. A package whose
	// versions were all removed exists with no ready versions.
	ListVersions(ctx context.Context, tenantID, registryID, name string) ([]Version, error)

	// SetDeprecations sets (message != "") or clears (message == "") the
	// deprecation message of each version in messages, in one write that
	// bumps the revision. It is a compare-and-swap: rev must be the
	// package's current revision or nothing is written and the error is
	// ErrRevConflict. A version that is not published is ErrNotFound.
	SetDeprecations(ctx context.Context, tenantID, registryID, name string, rev int64, messages map[string]string) (Package, error)

	// SetDistTag points tag at version, creating tag if it's new.
	// Returns ErrNotFound if version isn't an already-published version
	// of name.
	SetDistTag(ctx context.Context, tenantID, registryID, name, tag, version string) (Package, error)

	// DeleteDistTag removes tag. Returns ErrNotFound if tag doesn't
	// exist.
	DeleteDistTag(ctx context.Context, tenantID, registryID, name, tag string) (Package, error)

	// RemoveVersion soft-removes one ready version, given in any spelling of
	// the same release: its row turns removed (removed_at, removed_by), a
	// removed tombstone is written in the same transaction, the tags that
	// pointed at it are dropped and "latest" is recomputed when it was the
	// latest, and the revision is bumped. The tarball is not touched. The
	// package row stays, even when this was its last version, so the
	// registry keeps the name. ErrNotFound if there is no such ready
	// version; ErrRevConflict and ErrInvalidDistTag as Removal says. The
	// returned package is the one after the write.
	RemoveVersion(ctx context.Context, tenantID, registryID, name, version string, r Removal) (Package, Version, error)

	// RemovePackage soft-removes every ready version of the package in one
	// transaction, as RemoveVersion does each, and clears its dist-tags. The
	// package row stays. ErrNotFound if the package has no ready version;
	// ErrRevConflict if r.Rev is set and not current. It returns the removed
	// versions.
	RemovePackage(ctx context.Context, tenantID, registryID, name string, r Removal) (Package, []Version, error)

	// RestoreVersion turns a removed version ready again and clears its
	// removed tombstone in one transaction, bumps the revision and, when the
	// version is the highest stable one (or the package has no "latest"),
	// points "latest" at it. A version removed at or before notBefore is
	// ErrRetentionEnded (see registries.RestoreCutoff); a purged one ErrPurged; one in another state
	// ErrNotRemoved; one that does not exist ErrNotFound.
	RestoreVersion(ctx context.Context, tenantID, registryID, name, version string, notBefore time.Time) (Package, Version, error)

	// PurgeVersion marks a removed version purged and upgrades its
	// tombstone to purged, in one transaction. Deleting the tarball is the
	// caller's job, after this returns; calling it again for a purged
	// version succeeds and returns the row so the delete can be repeated.
	// ErrNotRemoved for a version still ready or pending, ErrNotFound if it
	// does not exist.
	PurgeVersion(ctx context.Context, tenantID, registryID, name, version, by string) (Version, error)

	// PurgePackage purges every removed version of the package as
	// PurgeVersion does, and returns them (purged ones from an earlier call
	// included). ErrNotRemoved if the package still has a ready or pending
	// version, ErrNotFound if it has no package row or nothing removed.
	PurgePackage(ctx context.Context, tenantID, registryID, name, by string) ([]Version, error)

	// ListStalePending returns up to limit pending claims older than
	// cutoff.
	ListStalePending(ctx context.Context, cutoff time.Time, limit int) ([]PendingClaim, error)

	// ReapPending deletes a pending claim that is still pending and older
	// than cutoff, calling deleteBlob while the row is locked and before it
	// is deleted: a publish that finishes concurrently waits on the lock and
	// then finds its claim gone (ErrClaimLost) instead of leaving a ready
	// version without a tarball. It reports false, without calling
	// deleteBlob, if the claim is gone, no longer pending or no longer
	// stale. If deleteBlob fails the claim stays.
	ReapPending(ctx context.Context, claim PendingClaim, cutoff time.Time, deleteBlob func(ctx context.Context) error) (reaped bool, err error)

	// DeleteRegistryRows deletes every package and version row of the
	// registry, for a purged registry. It is idempotent.
	DeleteRegistryRows(ctx context.Context, tenantID, registryID string) (int, error)

	// AllVersionsPurged reports whether nothing of the package is left to
	// serve or restore in any hosted registry of the tenant: every version
	// row of every package of that name is purged (or there is no row, as
	// after a registry purge). A ready, pending or removed version makes it
	// false.
	AllVersionsPurged(ctx context.Context, tenantID, name string) (bool, error)

	// FindHostedName returns a package whose name matches one of globs
	// ("*" is any run of characters) in a hosted registry of the tenant's
	// organisation other than excludeRegistryID, which may be another
	// tenant's. A package with nothing but purged versions no longer holds
	// its name. It backs the rule that a reservation cannot cover a name
	// another hosted registry already holds.
	FindHostedName(ctx context.Context, tenantID string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error)
}
