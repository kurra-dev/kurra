package main

import (
	"sync/atomic"

	"github.com/kurra-dev/kurra/internal/cache"
)

// lateBlocklistInvalidator forwards to the blocklist cache once it exists. The
// extensions that write block verdicts are built before the cache that wraps
// the checkers they feed, so they are handed this and the cache is set after.
// Until then, and in a build with no cache, invalidating does nothing.
type lateBlocklistInvalidator struct {
	inner atomic.Pointer[cache.BlocklistInvalidator]
}

func (l *lateBlocklistInvalidator) Set(inner cache.BlocklistInvalidator) {
	l.inner.Store(&inner)
}

// Invalidate implements cache.BlocklistInvalidator.
func (l *lateBlocklistInvalidator) Invalidate(tenantID, ecosystem, name string) {
	if inner := l.inner.Load(); inner != nil {
		(*inner).Invalidate(tenantID, ecosystem, name)
	}
}

var _ cache.BlocklistInvalidator = (*lateBlocklistInvalidator)(nil)
