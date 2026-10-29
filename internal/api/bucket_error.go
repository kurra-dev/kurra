package api

import (
	"errors"
	"net/http"

	"github.com/kurra-dev/kurra/internal/cache"
)

// Every tenant data path that needs storage answers a tenant without a
// bucket the same way: 424 Failed Dependency, code bucket_not_configured
// on JSON routes, and this message, which names the fix. 424 rather than a
// 5xx so package clients fail fast instead of retrying; nothing is wrong
// with the request or with kurra.
const (
	BucketNotConfiguredStatus  = http.StatusFailedDependency
	BucketNotConfiguredMessage = "kurra: this tenant has no storage configured; an admin must configure object storage"
)

// A tenant whose storage could not be resolved, say while the database is
// unreachable, is answered 503 with a short Retry-After: the failure is
// kurra's and passing, so clients should retry.
const (
	storageUnavailableMessage    = "kurra: this tenant's storage is unavailable, retry later"
	storageUnavailableRetryAfter = 5
)

// IsBucketNotConfigured reports whether err is only the tenant having no
// bucket. Each ecosystem renders it in its own client-visible error format.
func IsBucketNotConfigured(err error) bool {
	return errors.Is(err, cache.ErrBucketNotConfigured)
}
