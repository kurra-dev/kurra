package bucket

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"

	"github.com/kurra-dev/kurra/internal/storage"
)

// awsIdentity stands for every AWS S3 endpoint: bucket names are global on
// AWS, so the endpoint used to reach one doesn't change which bucket it is.
const awsIdentity = "aws"

// Identity names the physical bucket a config points at: the normalised
// endpoint host ("aws" for AWS, whichever endpoint reaches it) and the bucket
// name. Two configs with the same identity are the same bucket.
func Identity(authMode AuthMode, endpoint, name string) string {
	return endpointIdentity(authMode, endpoint) + "/" + name
}

func endpointIdentity(authMode AuthMode, endpoint string) string {
	// An assumed-role bucket is always reached through AWS's own endpoint.
	if endpoint == "" || authMode == AuthModeAssumeRole {
		return awsIdentity
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return strings.ToLower(strings.TrimSpace(endpoint))
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "amazonaws.com" || strings.HasSuffix(host, ".amazonaws.com") {
		return awsIdentity
	}
	port := u.Port()
	if (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
		port = ""
	}
	if port == "" {
		return host
	}
	return net.JoinHostPort(host, port)
}

// ErrBucketInUse means another tenant already uses the bucket a config points
// at.
var ErrBucketInUse = errors.New("bucket: another tenant already uses this bucket")

// CheckNotShared is the rule that each bucket belongs to one tenant: it
// refuses a config for tenantID whose identity matches another tenant's
// bucket in others. Allowing tenants to share a bucket later means relaxing
// this one function; every object key is already tenant- or
// registry-scoped.
func CheckNotShared(tenantID string, authMode AuthMode, endpoint, name string, others []Bucket) error {
	want := Identity(authMode, endpoint, name)
	for _, o := range others {
		if o.TenantID != tenantID && Identity(o.AuthMode, o.Endpoint, o.Name) == want {
			return ErrBucketInUse
		}
	}
	return nil
}

// MarkerKey is the object that records which tenant a bucket belongs to.
// kurra writes it once a tenant's bucket passes its first connection test,
// and reads it to prove that changed connection settings still reach the
// same bucket.
const MarkerKey = ".kurra/tenant"

// ReadMarker returns the tenant ID in store's marker, and false when there is
// none.
func ReadMarker(ctx context.Context, store storage.Store) (string, bool, error) {
	rc, err := store.Get(ctx, MarkerKey)
	if errors.Is(err, storage.ErrNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	defer func() { _ = rc.Close() }()
	b, err := io.ReadAll(io.LimitReader(rc, 256))
	if err != nil {
		return "", false, err
	}
	return strings.TrimSpace(string(b)), true, nil
}

// WriteMarker records tenantID as the owner of store's bucket.
func WriteMarker(ctx context.Context, store storage.Store, tenantID string) error {
	if _, err := store.Put(ctx, MarkerKey, strings.NewReader(tenantID)); err != nil {
		return fmt.Errorf("bucket: write ownership marker: %w", err)
	}
	return nil
}
