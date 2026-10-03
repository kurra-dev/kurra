// Package terraformpackage is a tenant's own published Terraform modules:
// unlike internal/api/terraform.go's mirror of registry.terraform.io,
// kurra is the origin for whatever a tenant uploads here — there's no
// upstream to defer to, and (same as Go modules) no public write
// protocol to mimic either: Terraform Cloud's own module publish is a
// proprietary VCS-webhook flow, not something the terraform CLI itself
// pushes to. internal/api/terraform.go checks a package here before
// falling through to the mirror on every module-registry read route, so
// a tenant's own namespace/name/system shadows (or simply never
// collides with) a public one.
//
// Addressed the same three-part way the read protocol already is
// (namespace/name/system, e.g. "acme/vpc/aws") — see
// docs/terraform/README.md.
package terraformpackage

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned by a Store lookup when the requested module or
// version doesn't exist.
var ErrNotFound = errors.New("terraformpackage: not found")

// ErrVersionExists is returned by PutVersion when this exact
// (namespace, name, system, version) is already uploaded — immutable
// once published, same posture as every other ecosystem here.
var ErrVersionExists = errors.New("terraformpackage: version already published")

// Package is one tenant's published Terraform module.
type Package struct {
	ID        string
	TenantID  string
	Namespace string
	Name      string
	System    string // target provider, e.g. "aws"
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Version is one uploaded version of a Package.
type Version struct {
	ID            string
	Version       string
	ContentDigest string // sha256 of the archive; also its blob storage key
	SizeBytes     int64
	CreatedAt     time.Time
}

// Store persists a tenant's published Terraform modules.
type Store interface {
	// GetPackage returns ErrNotFound if tenantID has no published
	// module with this namespace/name/system.
	GetPackage(ctx context.Context, tenantID, namespace, name, system string) (Package, error)

	// ListVersions returns ErrNotFound if the package itself doesn't
	// exist. Used to build the module-versions document.
	ListVersions(ctx context.Context, tenantID, namespace, name, system string) ([]Version, error)

	// GetVersion returns ErrNotFound if the version doesn't exist.
	GetVersion(ctx context.Context, tenantID, namespace, name, system, version string) (Version, error)

	// PutVersion creates the package row if this is its first version,
	// and inserts v. Returns ErrVersionExists if (namespace, name,
	// system, v.Version) is already uploaded, without calling store.
	//
	// The inserted row is the upload's claim on the version:
	// store writes the archive after the
	// insert and before commit, so a concurrent upload of the same
	// version waits on the claim and then gets ErrVersionExists. If store
	// fails, nothing is committed; store must clean up its own partial
	// write before returning, while the claim is still held.
	PutVersion(ctx context.Context, tenantID, namespace, name, system string, v Version, store func(ctx context.Context) error) (Package, Version, error)
}
