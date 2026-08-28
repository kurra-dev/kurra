package bucket

import (
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/sts"

	"github.com/therealgambo/cachegate/internal/storage"
	s3store "github.com/therealgambo/cachegate/internal/storage/s3"
)

// newAssumeRoleStore is a package-level var so tests can substitute a fake
// without a network dependency — mirrors internal/api/oci.go's
// ociAdapterFactory pattern.
var newAssumeRoleStore = func(stsClient stscreds.AssumeRoleAPIClient, presignTTL time.Duration, b Bucket) storage.Store {
	return s3store.NewAssumeRole(s3store.AssumeRoleConfig{
		Bucket:     b.Bucket,
		Region:     b.Region,
		RoleARN:    b.RoleARN,
		ExternalID: b.ExternalID,
		PresignTTL: presignTTL,
		STSClient:  stsClient,
	})
}

// ClientCache lazily builds and reuses one storage.Store (backed by one
// STS-assumed-role S3 client) per tenant, so an assumed-role session
// survives across requests instead of re-calling sts:AssumeRole on nearly
// every one — see storage/s3.NewAssumeRole's doc. Unlike
// internal/api/oci.go's upstreamCache (a blind TTL — fine for a cheap
// hostname lookup), an entry here is rebuilt only when the tenant's
// stored bucket config actually changes (detected by comparing a
// fingerprint of Bucket's fields, not a timer) — an assumed-role session
// is worth keeping for as long as its config stays the same.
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

// NewClientCache returns a ClientCache using stsClient (cachegate's own
// shared AWS identity) to assume each tenant's configured role.
func NewClientCache(stsClient *sts.Client, presignTTL time.Duration) *ClientCache {
	return &ClientCache{sts: stsClient, presignTTL: presignTTL, entries: make(map[string]cachedClient)}
}

// Get returns tenantID's cached Store if b hasn't changed since it was
// built, building (and caching) a fresh one otherwise.
func (c *ClientCache) Get(tenantID string, b Bucket) storage.Store {
	fp := fingerprint(b)

	c.mu.Lock()
	entry, ok := c.entries[tenantID]
	c.mu.Unlock()
	if ok && entry.fingerprint == fp {
		return entry.store
	}

	store := newAssumeRoleStore(c.sts, c.presignTTL, b)

	c.mu.Lock()
	c.entries[tenantID] = cachedClient{store: store, fingerprint: fp}
	c.mu.Unlock()
	return store
}

func fingerprint(b Bucket) string {
	return b.Bucket + "|" + b.Region + "|" + b.RoleARN + "|" + b.ExternalID
}
