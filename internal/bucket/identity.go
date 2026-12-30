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

// gcsIdentity stands for Google Cloud Storage, whose bucket names are global.
const gcsIdentity = "gcs"

// Identity names the physical bucket a config points at: the normalised
// endpoint host ("aws" for AWS, whichever endpoint reaches it) and the bucket
// name. Two configs with the same identity are the same bucket.
func Identity(authMode AuthMode, endpoint, name string) string {
	return endpointIdentity(authMode, endpoint) + "/" + name
}

func endpointIdentity(authMode AuthMode, endpoint string) string {
	if authMode == AuthModeGCPServiceAccount {
		return gcsIdentity
	}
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
	return readTenantID(ctx, store, MarkerKey)
}

func readTenantID(ctx context.Context, store storage.Store, key string) (string, bool, error) {
	rc, err := store.Get(ctx, key)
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

// ClaimKey is the object a tenant uploads itself to prove that a Google
// Cloud Storage bucket is its own before kurra uses it: kurra impersonates a
// service account another tenant could also name, but only the bucket's
// owner can write into it. It holds the tenant's ID.
const ClaimKey = ".kurra/claim"

// Errors CheckClaim reports.
var (
	ErrClaimMissing  = errors.New("bucket: the bucket has no claim object")
	ErrClaimMismatch = errors.New("bucket: the bucket's claim object names another tenant")
)

// CheckClaim returns nil only if store's claim object names tenantID.
func CheckClaim(ctx context.Context, store storage.Store, tenantID string) error {
	owner, found, err := readTenantID(ctx, store, ClaimKey)
	switch {
	case err != nil:
		return fmt.Errorf("bucket: read claim object: %w", err)
	case !found:
		return ErrClaimMissing
	case owner != tenantID:
		return ErrClaimMismatch
	}
	return nil
}
