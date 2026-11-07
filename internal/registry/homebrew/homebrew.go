// Package homebrew is the adapter a homebrew mirror fetches bottles through:
// an OCI adapter for ghcr.io, given the request's repository in place of the
// artifact's name.
//
// A homebrew artifact is named by its formula (openssl@3), so the gates,
// verdicts and catalog rows that read Artifact.Name see the formula. ghcr.io
// knows the bottles by repository (homebrew/core/openssl/3), so every call
// that reaches the upstream gets a copy of the artifact with Name set to the
// repository. The OCI adapter is held by field, never embedded: an embedded
// method would build its URL from the formula.
package homebrew

import (
	"context"
	"io"

	"github.com/kurra-dev/kurra/internal/registry"
	ociregistry "github.com/kurra-dev/kurra/internal/registry/oci"
)

// Ecosystem is the adapter's name.
const Ecosystem = "homebrew"

// BottleArtifact is the artifact a mirror's bottle is stored under: its
// registry, formula and digest, without the version, so the bytes stay where
// they are whatever the bottle map later learns about them.
func BottleArtifact(registryID, formula, digest string) registry.Artifact {
	art := registry.Artifact{Ecosystem: Ecosystem, Name: formula, Path: "blobs/" + digest, UpstreamID: registryID, RegistryID: registryID}
	art.StorageKey = registryID + "/" + art.CacheKey()
	return art
}

// Adapter fetches one repository's bottles and indexes from ghcr.io. It is
// built per request, for the repository the request names.
//
// It forwards only what a bottle fetch needs: fetching (with or without a
// credential), the conditional index fetch, tag resolution, the upstream host
// the gateway keys its limits by, and that a client checks a bottle's bytes
// against its digest. It deliberately implements none of the verifiers
// (registry signature, attestation, release time), which homebrew does not
// cover; a missing verifier skips its gate.
type Adapter struct {
	inner      *ociregistry.Adapter
	repository string
}

var (
	_ registry.CredentialedAdapter = (*Adapter)(nil)
	_ registry.TagAdapter          = (*Adapter)(nil)
	_ registry.ClientVerifier      = (*Adapter)(nil)
)

// New returns the adapter for repository's requests, over inner.
func New(inner *ociregistry.Adapter, repository string) *Adapter {
	return &Adapter{inner: inner, repository: repository}
}

// Repository is the ghcr.io repository the adapter fetches from.
func (a *Adapter) Repository() string { return a.repository }

func (a *Adapter) upstream(art registry.Artifact) registry.Artifact {
	art.Name = a.repository
	return art
}

// Name implements registry.Adapter.
func (a *Adapter) Name() string { return Ecosystem }

// UpstreamHost is the host the gateway keys rate limits, quota and backoff
// by: ghcr.io.
func (a *Adapter) UpstreamHost() string { return a.inner.UpstreamHost() }

// Fetch implements registry.Adapter.
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	return a.inner.Fetch(ctx, a.upstream(art))
}

// FetchWithCredential implements registry.CredentialedAdapter.
func (a *Adapter) FetchWithCredential(ctx context.Context, art registry.Artifact, cred registry.Credential) (io.ReadCloser, error) {
	return a.inner.FetchWithCredential(ctx, a.upstream(art), cred)
}

// FetchMetadata implements registry.MetadataAdapter.
func (a *Adapter) FetchMetadata(ctx context.Context, art registry.Artifact, cred *registry.Credential, etag string) (registry.MetadataResult, error) {
	return a.inner.FetchMetadata(ctx, a.upstream(art), cred, etag)
}

// IsTag implements registry.TagAdapter.
func (a *Adapter) IsTag(art registry.Artifact) bool { return a.inner.IsTag(a.upstream(art)) }

// ByDigest implements registry.TagAdapter. The artifact it returns keeps the
// formula as its name.
func (a *Adapter) ByDigest(art registry.Artifact, digest string) registry.Artifact {
	out := a.inner.ByDigest(a.upstream(art), digest)
	out.Name = art.Name
	return out
}

// ResolveTag implements registry.TagAdapter.
func (a *Adapter) ResolveTag(ctx context.Context, art registry.Artifact, cred *registry.Credential) (string, int64, error) {
	return a.inner.ResolveTag(ctx, a.upstream(art), cred)
}

// ClientVerifies implements registry.ClientVerifier: brew checks every
// bottle's sha256 and refuses a mismatch.
func (a *Adapter) ClientVerifies(art registry.Artifact) bool {
	return a.inner.ClientVerifies(a.upstream(art))
}
