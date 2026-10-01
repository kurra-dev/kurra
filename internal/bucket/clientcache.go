package bucket

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/sts"

	"github.com/kurra-dev/kurra/internal/storage"
	s3store "github.com/kurra-dev/kurra/internal/storage/s3"
)

// newStore is a package-level var so tests can substitute a fake without a
// network dependency — mirrors internal/api/oci.go's ociAdapterFactory
// pattern. Branches on b.AuthMode: AuthModeAssumeRole reaches a real AWS
// bucket via STS (using stsClient — kurra's own shared AWS identity);
// AuthModeStatic reaches any S3-compatible endpoint with b's own stored
// access key, the same s3store.New an operator-level default backend
// uses (see cmd/kurra/main.go).
var newStore = func(ctx context.Context, stsClient stscreds.AssumeRoleAPIClient, presignTTL time.Duration, b ResolvedBucket) (storage.Store, error) {
	switch b.AuthMode {
	case AuthModeStatic:
		return s3store.New(ctx, s3store.Config{
			Bucket:          b.Name,
			Region:          b.Region,
			Endpoint:        b.Endpoint,
			PublicEndpoint:  b.PublicEndpoint,
			ForcePathStyle:  b.ForcePathStyle,
			AccessKeyID:     b.AccessKeyID,
			SecretAccessKey: b.SecretAccessKey,
			PresignTTL:      presignTTL,
			// b.Endpoint is tenant-supplied (validated once, at write
			// time, by internal/api/bucket.go's IsSafeUpstreamURL) — see
			// Config.RestrictEndpointToSafeHosts's doc (security-audit
			// Finding 4, 2026-09-28) for the DNS-rebinding gap this
			// closes. Unlike the operator-level default backend
			// (cmd/kurra/main.go's own s3store.New call), this endpoint
			// is never trusted config.
			RestrictEndpointToSafeHosts: true,
			// An org owner approved a private endpoint for this bucket
			// (internal/api/bucket.go) — loopback/link-local/metadata
			// remain blocked. Bound to this store, not a shared list.
			AllowPrivateEndpoint: b.AllowPrivateEndpoint,
		})
	default: // AuthModeAssumeRole
		return s3store.NewAssumeRole(s3store.AssumeRoleConfig{
			Bucket:         b.Name,
			Region:         b.Region,
			RoleARN:        b.RoleARN,
			ExternalID:     b.ExternalID,
			ForcePathStyle: b.ForcePathStyle,
			PresignTTL:     presignTTL,
			STSClient:      stsClient,
		}), nil
	}
}

// ClientCache lazily builds and reuses one storage.Store (backed by one S3
// client) per tenant, so an assumed-role session survives across requests
// instead of re-calling sts:AssumeRole on nearly every one — see
// storage/s3.NewAssumeRole's doc. AuthModeStatic entries are cached the
// same way for consistency, though a static client has no session to
// refresh. Unlike internal/api/oci.go's upstreamCache (a blind TTL — fine
// for a cheap hostname lookup), an entry here is rebuilt only when the
// tenant's stored bucket config actually changes (detected by comparing a
// fingerprint of Bucket's fields, not a timer).
type ClientCache struct {
	sts        stscreds.AssumeRoleAPIClient
	presignTTL time.Duration

	mu      sync.Mutex
	entries map[string]cachedClient // tenantID -> ...
}

type cachedClient struct {
	store       storage.Store
	fingerprint string
}

// NewClientCache returns a ClientCache using stsClient (kurra's own
// shared AWS identity) to assume each AuthModeAssumeRole tenant's
// configured role.
func NewClientCache(stsClient *sts.Client, presignTTL time.Duration) *ClientCache {
	return &ClientCache{sts: stsClient, presignTTL: presignTTL, entries: make(map[string]cachedClient)}
}

// Get returns tenantID's cached Store if b hasn't changed since it was
// built, building (and caching) a fresh one otherwise.
func (c *ClientCache) Get(ctx context.Context, tenantID string, b ResolvedBucket) (storage.Store, error) {
	fp := fingerprint(b)

	c.mu.Lock()
	entry, ok := c.entries[tenantID]
	c.mu.Unlock()
	if ok && entry.fingerprint == fp {
		return entry.store, nil
	}

	store, err := newStore(ctx, c.sts, c.presignTTL, b)
	if err != nil {
		return nil, fmt.Errorf("bucket: build client for tenant %s: %w", tenantID, err)
	}

	c.mu.Lock()
	c.entries[tenantID] = cachedClient{store: store, fingerprint: fp}
	c.mu.Unlock()
	return store, nil
}

func fingerprint(b ResolvedBucket) string {
	return string(b.AuthMode) + "|" + b.Name + "|" + b.Region + "|" + b.Endpoint + "|" + b.PublicEndpoint + "|" + fmt.Sprint(b.AllowPrivateEndpoint) + "|" +
		b.RoleARN + "|" + b.ExternalID + "|" + b.AccessKeyID + "|" + b.SecretAccessKey
}
