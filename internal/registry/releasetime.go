package registry

import (
	"context"
	"time"
)

// TimeAuthority says who states the publish times a ReleaseTimeAdapter
// reports.
type TimeAuthority int

const (
	// TimeUnspecified is the zero value. It is treated like TimeByPublisher,
	// so an adapter that declares nothing is held to the stricter rule.
	TimeUnspecified TimeAuthority = iota
	// TimeByRegistry: set by the registry when it accepts a version; a
	// publisher cannot choose it.
	TimeByRegistry
	// TimeByRepository: a repository's own record, such as a file's
	// modification time. Trusted like TimeByRegistry, but declared apart
	// because whoever runs the repository controls it.
	TimeByRepository
	// TimeByPublisher: stated by the publisher or builder, such as a commit
	// date, a build time or an index field the publisher writes.
	TimeByPublisher
)

// Asserted reports whether a publisher can choose the time, so the policy
// must not rely on it alone.
func (a TimeAuthority) Asserted() bool { return a == TimeByPublisher || a == TimeUnspecified }

// ReleaseTimeAdapter is implemented by adapters whose upstream states when
// versions of a package were published. It backs the enterprise minimum
// release age policy; an adapter that does not implement it is simply not
// covered by that policy.
type ReleaseTimeAdapter interface {
	Adapter
	// ReleaseTimeAuthority says who states the times for the upstream this
	// adapter is configured with.
	ReleaseTimeAuthority() TimeAuthority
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
