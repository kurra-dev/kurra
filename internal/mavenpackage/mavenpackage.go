// Package mavenpackage is a tenant's own published Maven artifacts:
// unlike internal/registry/maven's mirror of repo1.maven.org, kurra is
// the origin for whatever a tenant `mvn deploy`s here — there's no
// upstream to defer to. internal/api/maven.go checks a package here
// before falling through to the mirror on GET, so a tenant's own
// groupId:artifactId shadows (or simply never collides with) a public one.
//
// A Maven "version" is several independently-PUT files (the jar, the pom,
// sources/javadoc jars, ...) rather than one tarball — see File's doc. See
// docs/maven/README.md.
package mavenpackage

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned by a Store lookup when the requested package,
// version, or file doesn't exist.
var ErrNotFound = errors.New("mavenpackage: not found")

// ErrFileExists is returned by PutFile when this exact (name, path)
// already has a deployed file — Maven artifacts are immutable per-path
// once deployed, matching every real Maven repository manager's
// "cannot overwrite a released artifact" behavior. A client must bump
// the version (or classifier) to deploy new content.
var ErrFileExists = errors.New("mavenpackage: file already deployed")

// Package is one tenant's published Maven package — a groupId:artifactId
// coordinate. Name is exactly what mavenParsePath (internal/api/maven.go)
// builds: "groupId:artifactId".
type Package struct {
	ID         string
	TenantID   string
	GroupID    string
	ArtifactID string
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// Name returns the package's "groupId:artifactId" coordinate, matching
// registry.Artifact.Name for a Maven artifact.
func (p Package) Name() string {
	return p.GroupID + ":" + p.ArtifactID
}

// Version is one deployed version of a Package — just the version
// string and when it first appeared; the files themselves are File.
type Version struct {
	ID        string
	Version   string
	CreatedAt time.Time
}

// File is one deployed file within a version (the jar, the pom, a
// sources/javadoc jar, a classifier variant, ...). Path is the full
// Maven 2 layout path relative to the repository root (mavenParsePath's
// input) — also used as the registry.Artifact.Path segment of the
// storage key. Checksums are always server-computed from the stored
// bytes, never a client's own `.sha1`/`.md5` PUT — see PutFile's doc.
type File struct {
	ID            string
	Path          string
	ContentDigest string // sha256 of the file; also its blob storage key
	SHA1          string // Maven's own convention checksum, server-computed
	MD5           string // likewise
	SizeBytes     int64
	CreatedAt     time.Time
}

// Store persists a tenant's published Maven packages.
type Store interface {
	// GetPackage returns ErrNotFound if tenantID has no published
	// package with this groupID/artifactID.
	GetPackage(ctx context.Context, tenantID, groupID, artifactID string) (Package, error)

	// ListVersions returns ErrNotFound if the package itself doesn't
	// exist. Ordered oldest-first
	// — used to build maven-metadata.xml's <versioning> element.
	ListVersions(ctx context.Context, tenantID, groupID, artifactID string) ([]Version, error)

	// GetFile returns ErrNotFound if no file has been deployed at path
	// within groupID/artifactID/version.
	GetFile(ctx context.Context, tenantID, groupID, artifactID, version, path string) (File, error)

	// PutFile creates the package and version rows if this is their
	// first file, and inserts f. Returns ErrFileExists if path is
	// already deployed for this package, without calling store.
	//
	// The inserted file row is the deploy's claim:
	// store writes the bytes after the insert
	// and before commit, so a concurrent deploy of the same path waits on
	// the claim and then gets ErrFileExists. If store fails, nothing is
	// committed; store must clean up its own partial write before
	// returning, while the claim is still held.
	PutFile(ctx context.Context, tenantID, groupID, artifactID, version string, f File, store func(ctx context.Context) error) (Package, File, error)

	// DeleteVersion removes every file under version and the version
	// row itself — the admin-API delete path (mvn deploy's own wire
	// protocol has no delete). If it was the package's last remaining
	// version, the package row is removed too. Returns ErrNotFound if the version doesn't exist.
	DeleteVersion(ctx context.Context, tenantID, groupID, artifactID, version string) error
}
