package ociregistry

import (
	"context"
	"io"
)

// ManifestPush is a manifest push as a ManifestGate sees it.
type ManifestPush struct {
	Repo string
	// Tag is the tag the manifest is pushed under; empty when it is pushed by
	// digest.
	Tag    string
	Digest string
	// MediaType is the manifest's media type and Body its exact bytes.
	MediaType string
	Body      []byte
	// OpenBlob opens a blob the manifest names, which the repository is
	// known to hold when the gate runs. The caller bounds what it reads.
	OpenBlob func(ctx context.Context, digest string) (io.ReadCloser, error)
}

// ManifestGate lets the owner of a registry add rules to what the engine
// accepts, for registries whose content has more structure than a bare
// manifest (a Helm chart, say). The engine knows nothing of those rules.
type ManifestGate interface {
	// CheckManifest runs for every manifest push, after its blobs and
	// children are known to exist and before anything is stored. An *Error
	// refuses the push with its status and code; any other error is a 500.
	CheckManifest(ctx context.Context, push ManifestPush) error
	// ReserveManifest runs after CheckManifest, immediately before the
	// manifest and its tag are stored. A gate that publishes something of
	// its own on a push claims it here: pushes racing for the same thing
	// pass CheckManifest together, and only one may reserve it, the others
	// being refused (as for CheckManifest) before their tag moves. release,
	// when not nil, undoes the claim if storing the manifest then fails.
	ReserveManifest(ctx context.Context, push ManifestPush) (release func(), err error)
	// ManifestStored runs after the manifest and its tag are stored.
	ManifestStored(ctx context.Context, push ManifestPush)
	// ManifestRemoved runs after a DELETE request removed the manifest with
	// the digest from the repository.
	ManifestRemoved(ctx context.Context, repo, digest string)
}

// ManifestReadGate is implemented by a ManifestGate that also decides which
// stored manifests a read may see.
type ManifestReadGate interface {
	// CheckManifestRead runs for a manifest read by digest and for each manifest
	// a referrers listing would return. ErrNotFound hides the manifest; any
	// other error fails the request.
	CheckManifestRead(ctx context.Context, repo string, m Manifest) error
}

// TagListGate is implemented by a ManifestGate that also decides which tags a
// tag listing shows.
type TagListGate interface {
	// FilterTags returns the tags of repo, in the same order, that a listing
	// may show.
	FilterTags(ctx context.Context, repo string, tags []string) ([]string, error)
}

// readable asks the gate, when it has a say over reads, whether m may be seen.
func (e *Engine) readable(ctx context.Context, repo string, m Manifest) error {
	rg, ok := e.cfg.Gate.(ManifestReadGate)
	if !ok {
		return nil
	}
	return rg.CheckManifestRead(ctx, repo, m)
}

// NewError returns a registry error with the given status and spec code, for
// a ManifestGate that refuses a push.
func NewError(status int, code, format string, args ...any) *Error {
	return newError(status, code, format, args...)
}

func (e *Engine) push(repo, tag, digest string, p parsedManifest, body []byte) ManifestPush {
	return ManifestPush{
		Repo: repo, Tag: tag, Digest: digest, MediaType: p.mediaType, Body: body,
		OpenBlob: func(ctx context.Context, d string) (io.ReadCloser, error) {
			b, err := e.meta.FindBlob(ctx, e.scope, repo, d)
			if err != nil {
				return nil, err
			}
			return e.blobs.Get(ctx, b.StorageKey, 0, -1)
		},
	}
}
