// Package manifesttag is the OCI tag->digest index a tenant-hosted virtual
// Helm registry (internal/helmregistry) needs that a mirror
// (internal/upstream) never does: a mirror always defers tag resolution
// live to its real upstream on every request; a virtual registry has no
// upstream to defer to, so kurra has to be the origin of truth for
// tag->digest itself. See internal/helmvirtual.
package manifesttag

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned by Store lookups when the requested tag doesn't
// exist.
var ErrNotFound = errors.New("manifesttag: not found")

// Tag is one OCI repository:tag pointer within a virtual Helm registry.
type Tag struct {
	RegistryID string
	Repository string
	TagName    string
	Digest     string
	MediaType  string
	SizeBytes  int64
	UpdatedAt  time.Time
}

// Store persists a virtual registry's tag->digest index.
type Store interface {
	// UpsertTag repoints (repository, tag) to digest — pushing the same
	// tag again is expected to repoint it, matching real registry
	// "latest gets repointed" semantics.
	UpsertTag(ctx context.Context, registryID, repository, tag, digest, mediaType string, sizeBytes int64) (Tag, error)

	// ResolveTag returns ErrNotFound if the tag doesn't exist.
	ResolveTag(ctx context.Context, registryID, repository, tag string) (Tag, error)

	// ListTags returns every tag for registryID, across all repositories.
	ListTags(ctx context.Context, registryID string) ([]Tag, error)

	DeleteTag(ctx context.Context, registryID, repository, tag string) error
}
