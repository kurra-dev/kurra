package helmhosted

import (
	"context"
	"errors"
	"time"

	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/signature"
)

// Errors of a Store.
var (
	// ErrRepoBound means the chart name is already bound to another
	// repository of the registry.
	ErrRepoBound = errors.New("helmhosted: the chart name is bound to another repository")
	// ErrVersionConflict means the chart version already exists with other
	// content.
	ErrVersionConflict = errors.New("helmhosted: the chart version exists with other content")
	// ErrVersionRemoved means the chart version is tombstoned.
	ErrVersionRemoved = errors.New("helmhosted: the chart version was removed")
)

// Version is one accepted push of a chart version: the manifest that carried
// it and what the chart repository index needs to describe it.
type Version struct {
	TenantID   string
	RegistryID string
	Name       string
	// Version is the chart version as published and VersionKey its canonical
	// key (build metadata dropped), under which versions are compared.
	Version    string
	VersionKey string
	Repo       string
	Tag        string
	// ManifestDigest identifies the manifest. A chart pushed again with a
	// provenance file has another manifest and the same ChartDigest.
	ManifestDigest string
	// ChartDigest is the digest of the chart archive layer, the identity of
	// the chart's content; ProvDigest the provenance layer's, empty without.
	ChartDigest string
	ChartSize   int64
	ProvDigest  string
	// Signature is what checking the provenance file found when this push was
	// accepted. Its State is empty for a push made before that was kept.
	Signature signature.Record
	// Metadata is the chart's own metadata (its config blob).
	Metadata map[string]any
	PushedAt time.Time
}

// Store holds what a hosted Helm registry knows about charts beyond the OCI
// metadata: which repository a chart name lives in and which versions were
// pushed. Every call is scoped to a tenant and one of its registries.
type Store interface {
	// ChartRepo returns the repository the chart name is bound to.
	ChartRepo(ctx context.Context, tenantID, registryID, name string) (repo string, bound bool, err error)
	// Versions returns the pushes of a chart version, newest first. It reads
	// them after any Record of the version in progress has finished.
	Versions(ctx context.Context, tenantID, registryID, name, versionKey string) ([]Version, error)
	// Record stores an accepted push. The first push of a chart name binds
	// the name to the repository (ErrRepoBound if it is bound to another);
	// a version that exists with another chart digest is ErrVersionConflict,
	// and a tombstoned version ErrVersionRemoved. Recording the same push
	// again changes nothing.
	Record(ctx context.Context, v Version) error
	// Forget removes the push Record stored for v, and the binding of its
	// chart name to a repository when no version of the name is left. For
	// a push whose manifest then could not be stored. Forgetting a push
	// that is not recorded is not an error.
	Forget(ctx context.Context, v Version) error
	// Live returns the chart versions the repository index lists: the newest
	// push of each version whose tag still points at it and whose manifest is
	// not removed.
	Live(ctx context.Context, tenantID, registryID string) ([]Version, error)
	// LiveFingerprint identifies what Live returns without returning it: it
	// changes whenever a version enters or leaves the index or the push it
	// lists changes, whichever write did it (a push, a tag moved or deleted
	// through the OCI API, a removal, a restore). It is computed by the
	// database from the same rows, so it is never older than they are.
	LiveFingerprint(ctx context.Context, tenantID, registryID string) (string, error)
	// LiveVersion returns the live push of the chart version, spelled as it
	// was published.
	LiveVersion(ctx context.Context, tenantID, registryID, name, version string) (Version, bool, error)
	// ByManifest returns the push recorded for a manifest of a repository.
	ByManifest(ctx context.Context, tenantID, registryID, repo, digest string) (Version, bool, error)
	// ByContent returns the pushes recorded in a repository whose chart
	// archive or provenance file is the blob digest names.
	ByContent(ctx context.Context, tenantID, registryID, repo, digest string) ([]Version, error)
	// DeleteRegistryRows removes every row of the registry. Deleting nothing
	// is not an error.
	DeleteRegistryRows(ctx context.Context, tenantID, registryID string) error
	// HostedNames answers the reservation rules' questions about the chart
	// names hosted registries of the organization hold; its "repositories"
	// are chart names.
	ociregistry.HostedNames
}
