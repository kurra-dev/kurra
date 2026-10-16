package ociimage

import "context"

// HostedSource reads what the hosted registries of an ecosystem (docker or
// helm) hold, for the package detail of an image or chart published to one. A
// mirror's tags and manifest structure are recorded as it pulls them; a hosted
// registry already keeps both, so they are read from it as they are and only
// live content is returned: a removed image or chart is not found.
//
// ecosystem is docker or helm and name the repository or, for Helm, the chart.
// A name held by hosted registries of the tenant more than once is answered
// from all of them.
type HostedSource interface {
	// ListTags returns the tags of live manifests, most recently moved first.
	ListTags(ctx context.Context, tenantID, ecosystem, name string, filter TagListFilter) (TagPage, error)
	// TagsOf returns the tags that point at the live manifest with the
	// digest, most recently moved first.
	TagsOf(ctx context.Context, tenantID, ecosystem, name, digest string) ([]string, error)
	// ManifestBody returns the bytes of the live manifest with the digest.
	ManifestBody(ctx context.Context, tenantID, ecosystem, name, digest string) (body []byte, found bool, err error)
	// BlobBody returns the blob with the digest, which a live manifest of the
	// repository names, unless it is longer than limit bytes (found is then
	// false).
	BlobBody(ctx context.Context, tenantID, ecosystem, name, digest string, limit int64) (body []byte, found bool, err error)
}
