package bucket

import (
	"context"
	"fmt"
	"sync"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/sts"

	"github.com/kurra-dev/kurra/internal/storage"
	s3store "github.com/kurra-dev/kurra/internal/storage/s3"
)

// STSSource supplies the STS client kurra assumes tenant roles with. It is
// asked only when a tenant uses AuthModeAssumeRole, so a deployment with no
// AWS presence never loads AWS configuration.
type STSSource interface {
	AssumeRoleClient(ctx context.Context) (stscreds.AssumeRoleAPIClient, error)
}

// LazySTS builds an STS client from the AWS SDK's default configuration on
// first use and reuses it.
type LazySTS struct {
	Region string

	once   sync.Once
	client *sts.Client
	err    error
}

// AssumeRoleClient implements STSSource.
func (l *LazySTS) AssumeRoleClient(ctx context.Context) (stscreds.AssumeRoleAPIClient, error) {
	l.once.Do(func() {
		cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(l.Region))
		if err != nil {
			l.err = fmt.Errorf("bucket: load AWS configuration for STS: %w", err)
			return
		}
		l.client = sts.NewFromConfig(cfg)
	})
	return l.client, l.err
}

// StaticSTS is an STSSource with a fixed client, for tests.
type StaticSTS struct{ Client stscreds.AssumeRoleAPIClient }

// AssumeRoleClient implements STSSource.
func (s StaticSTS) AssumeRoleClient(context.Context) (stscreds.AssumeRoleAPIClient, error) {
	return s.Client, nil
}

// newStore is a package-level var so tests can substitute a fake without a
// network dependency. Branches on b.AuthMode: AuthModeAssumeRole reaches an
// AWS bucket through STS (kurra's own shared AWS identity); AuthModeStatic
// reaches any S3-compatible endpoint with b's own stored access key.
var newStore = func(ctx context.Context, stsSource STSSource, presignTTL time.Duration, b ResolvedBucket) (storage.Store, error) {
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
			// The endpoint is tenant-supplied: every dial is re-checked
			// against netguard, so DNS re-pointed at a loopback, private or
			// metadata address after the config was saved is refused.
			RestrictEndpointToSafeHosts: true,
			// An org owner approved a private endpoint for this bucket;
			// loopback, link-local and metadata stay blocked.
			AllowPrivateEndpoint: b.AllowPrivateEndpoint,
		})
	default: // AuthModeAssumeRole
		if stsSource == nil {
			return nil, fmt.Errorf("bucket: this deployment cannot assume AWS roles")
		}
		client, err := stsSource.AssumeRoleClient(ctx)
		if err != nil {
			return nil, err
		}
		return s3store.NewAssumeRole(s3store.AssumeRoleConfig{
			Bucket:         b.Name,
			Region:         b.Region,
			RoleARN:        b.RoleARN,
			ExternalID:     b.ExternalID,
			ForcePathStyle: b.ForcePathStyle,
			PublicEndpoint: b.PublicEndpoint,
			PresignTTL:     presignTTL,
			STSClient:      client,
		}), nil
	}
}

// ClientCache lazily builds and reuses one storage.Store (backed by one S3
// client) per tenant, so an assumed-role session survives across requests
// instead of re-calling sts:AssumeRole on nearly every one — see
// storage/s3.NewAssumeRole's doc. AuthModeStatic entries are cached the
// same way for consistency, though a static client has no session to
// refresh. An entry is rebuilt only when the tenant's stored bucket config
// actually changes (detected by comparing a fingerprint of Bucket's fields,
// not a timer).
type ClientCache struct {
	sts        STSSource
	presignTTL time.Duration

	mu      sync.Mutex
	entries map[string]cachedClient // tenantID -> ...
}

type cachedClient struct {
	store       storage.Store
	fingerprint string
}

// NewClientCache returns a ClientCache using stsSource (kurra's own shared
// AWS identity) to assume each AuthModeAssumeRole tenant's configured role.
func NewClientCache(stsSource STSSource, presignTTL time.Duration) *ClientCache {
	return &ClientCache{sts: stsSource, presignTTL: presignTTL, entries: make(map[string]cachedClient)}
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
	return string(b.AuthMode) + "|" + b.Name + "|" + b.Region + "|" + b.Endpoint + "|" + b.PublicEndpoint + "|" + fmt.Sprint(b.ForcePathStyle) + "|" +
		fmt.Sprint(b.AllowPrivateEndpoint) + "|" + b.RoleARN + "|" + b.ExternalID + "|" + b.AccessKeyID + "|" + b.SecretAccessKey
}
