// Package pypipackage is a tenant's own published PyPI projects: unlike
// internal/registry/pypi's mirror of pypi.org, kurra is the origin for
// whatever a tenant `twine upload`s here — there's no upstream to defer
// to. internal/api/pypi.go checks a package here before falling through
// to the mirror on both the simple-index and file routes, so a tenant's
// own project name shadows (or simply never collides with) a public
// one.
//
// One Package has several File rows — a PyPI "release" is typically an
// sdist plus one or more wheels, independently uploaded — keyed by the
// PEP 503-normalized project name rather than the display name a
// client's upload declared; see Package's doc and docs/pypi/README.md.
package pypipackage

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
)

// ErrNotFound is returned by a Store lookup when the requested package
// or file doesn't exist.
var ErrNotFound = errors.New("pypipackage: not found")

// ErrFileExists is returned by PutFile when this exact filename is
// already uploaded — PyPI files are immutable once uploaded, matching
// real PyPI/Warehouse's own "cannot overwrite an existing file" behavior
// (twine's own retry-on-409 logic depends on this).
var ErrFileExists = errors.New("pypipackage: file already uploaded")

// pep503NonAlnum matches PEP 503's "run of -, _, or ." separator.
var pep503NonAlnum = regexp.MustCompile(`[-_.]+`)

// NormalizeName applies PEP 503's project-name normalization: lowercase,
// every run of -/_/. collapsed to a single -. PyPI treats two names
// differing only in case or separator choice as the same project; every
// Store lookup here is keyed by this, never the display name a client's
// upload declared.
func NormalizeName(name string) string {
	return pep503NonAlnum.ReplaceAllString(strings.ToLower(name), "-")
}

// Package is one tenant's published PyPI project.
type Package struct {
	ID             string
	TenantID       string
	NormalizedName string // PEP 503-normalized — the actual lookup key
	DisplayName    string // as the upload itself declared it
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// File is one uploaded file (an sdist or a wheel) within a release.
type File struct {
	ID       string
	Version  string
	Filename string
	FileType string // "sdist" or "bdist_wheel"
	// Metadata is the upload form's own fields (summary/author/
	// classifiers/requires_dist/...) verbatim, minus the file content
	// and the client-declared digests — see ContentDigest's doc.
	Metadata      map[string]any
	ContentDigest string // sha256 of the file; also its blob storage key
	SizeBytes     int64
	CreatedAt     time.Time
}

// Store persists a tenant's published PyPI projects.
type Store interface {
	// GetPackage returns ErrNotFound if tenantID has no published
	// project with this normalized name.
	GetPackage(ctx context.Context, tenantID, normalizedName string) (Package, error)

	// ListFiles returns every uploaded file across every release,
	// oldest-first — used to build the PEP 691 simple-index document.
	// Returns ErrNotFound if the package itself doesn't exist.
	ListFiles(ctx context.Context, tenantID, normalizedName string) ([]File, error)

	// GetFile returns ErrNotFound if no file by this name has been
	// uploaded.
	GetFile(ctx context.Context, tenantID, normalizedName, filename string) (File, error)

	// PutFile creates the package row if this is its first file
	// (find-or-create, keyed by normalizedName; displayName is only
	// used on first creation), and inserts f. Returns ErrFileExists if
	// f.Filename is already uploaded, without calling store.
	//
	// The inserted row is the upload's claim:
	// store writes the file after the insert
	// and before commit, so a concurrent upload of the same filename
	// waits on the claim and then gets ErrFileExists. If store fails,
	// nothing is committed; store must clean up its own partial write
	// before returning, while the claim is still held.
	PutFile(ctx context.Context, tenantID, normalizedName, displayName string, f File, store func(ctx context.Context) error) (Package, File, error)

	// DeleteRelease removes every file for version and, if nothing else
	// remains, the package row too — the admin-API delete path (twine's
	// own wire protocol has no delete). Returns ErrNotFound if the
	// package has no files under version.
	DeleteRelease(ctx context.Context, tenantID, normalizedName, version string) error
}
