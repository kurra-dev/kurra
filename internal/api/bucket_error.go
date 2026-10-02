package api

import (
	"errors"
	"net/http"

	"github.com/kurra-dev/kurra/internal/cache"
)

// BucketNotConfiguredStatus and BucketNotConfiguredMessage are what a
// hosted publish answers when the tenant has no storage bucket: 424, the
// same as the mirror path (handleFetchError) and OCI push. Not retriable,
// so npm/cargo/pip clients fail fast instead of retrying a bare 502.
const (
	BucketNotConfiguredStatus  = http.StatusFailedDependency
	BucketNotConfiguredMessage = "kurra: no storage bucket configured for this tenant — an admin must configure one before publishing"
)

// IsBucketNotConfigured reports whether a publish failed only because the
// tenant has no bucket. Each publish handler renders it in its own
// client-visible error format.
func IsBucketNotConfigured(err error) bool {
	return errors.Is(err, cache.ErrBucketNotConfigured)
}
