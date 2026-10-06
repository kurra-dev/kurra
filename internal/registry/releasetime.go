package registry

import (
	"context"
	"time"
)

// ReleaseTimeAdapter is implemented by adapters whose upstream states when
// versions of a package were published. It backs the enterprise minimum
// release age policy; an adapter that does not implement it is simply not
// covered by that policy.
type ReleaseTimeAdapter interface {
	Adapter
	// ReleaseVersion names what a's publish time is keyed by, without any
	// I/O: normally the package version (npm reads it from the tarball name
	// in a.Path, the rest from a.Version), but the file name for PyPI, where
	// a release can gain files later. ok is false when a is not a package
	// file (an index document, say), which the policy does not apply to.
	ReleaseVersion(a Artifact) (version string, ok bool)
	// ReleaseTimes fetches the upstream's publish times for a's package,
	// keyed as ReleaseVersion spells it. A key the upstream gives no time
	// for is absent from the map. Registry-set times are preferred over
	// publisher-set ones. cred is nil for an anonymous request.
	ReleaseTimes(ctx context.Context, a Artifact, cred *Credential) (map[string]time.Time, error)
}
