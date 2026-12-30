package bucket

import (
	"context"
	"fmt"
	"sync"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/storage"
	gcsstore "github.com/kurra-dev/kurra/internal/storage/gcs"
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

// storeOptions are a built store's settings that are not the bucket's own.
type storeOptions struct {
	presignTTL time.Duration
	// readIdle is s3store.Config.ReadIdleTimeout, and partSize its
	// CommitPartSize.
	readIdle time.Duration
	partSize int64
}

// newStore is a package-level var so tests can substitute a fake without a
// network dependency. Branches on b.AuthMode: AuthModeAssumeRole reaches an
// AWS bucket through STS (kurra's own shared AWS identity); AuthModeStatic
// reaches any S3-compatible endpoint with b's own stored access key.
var newStore = func(ctx context.Context, stsSource STSSource, o storeOptions, b ResolvedBucket) (storage.Store, error) {
	switch b.AuthMode {
	case AuthModeGCPServiceAccount:
		return gcsstore.New(ctx, gcsstore.Config{
			Bucket:          b.Name,
			ServiceAccount:  b.ServiceAccount,
			ReadIdleTimeout: o.readIdle,
			CommitPartSize:  o.partSize,
			PresignTTL:      o.presignTTL,
		})
	case AuthModeStatic:
		return s3store.New(ctx, s3store.Config{
			Bucket:          b.Name,
			Region:          b.Region,
			Endpoint:        b.Endpoint,
			PublicEndpoint:  b.PublicEndpoint,
			ForcePathStyle:  b.ForcePathStyle,
			AccessKeyID:     b.AccessKeyID,
			SecretAccessKey: b.SecretAccessKey,
			PresignTTL:      o.presignTTL,
			ReadIdleTimeout: o.readIdle,
			CommitPartSize:  o.partSize,
			// The endpoint is tenant-supplied: every dial is re-checked
			// against netguard, so DNS re-pointed at a loopback, private or
			// metadata address after the config was saved is refused.
			RestrictEndpointToSafeHosts: true,
			// An org owner approved a private endpoint for this bucket;
			// loopback, link-local and metadata stay blocked.
			AllowPrivateEndpoint: b.AllowPrivateEndpoint,
		})
	default: // AuthModeAssumeRole
		if b.ExternalID == "" {
			return nil, ErrNoExternalID
		}
		if stsSource == nil {
			return nil, fmt.Errorf("bucket: this deployment cannot assume AWS roles")
		}
		client, err := stsSource.AssumeRoleClient(ctx)
		if err != nil {
			return nil, err
		}
		return s3store.NewAssumeRole(s3store.AssumeRoleConfig{
			Bucket:          b.Name,
			Region:          b.Region,
			RoleARN:         b.RoleARN,
			ExternalID:      b.ExternalID,
			ForcePathStyle:  b.ForcePathStyle,
			PublicEndpoint:  b.PublicEndpoint,
			PresignTTL:      o.presignTTL,
			ReadIdleTimeout: o.readIdle,
			CommitPartSize:  o.partSize,
			STSClient:       client,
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
	sts  STSSource
	opts storeOptions

	// wrap, when set, decorates every store the cache hands out.
	wrap func(storage.Store) storage.Store

	mu      sync.Mutex
	entries map[string]cachedClient // tenantID -> ...
}

type cachedClient struct {
	store storage.Store
	// raw is store before wrap, whose connections a replacement closes.
	raw         storage.Store
	fingerprint string
}

// ClientCacheOption configures a ClientCache.
type ClientCacheOption func(*ClientCache)

// WithInstrumentation wraps every store in storage.NewInstrumentedStore, so
// each storage call has a span and a duration metric.
func WithInstrumentation(tp trace.TracerProvider, mp metric.MeterProvider) ClientCacheOption {
	return func(c *ClientCache) {
		c.wrap = func(s storage.Store) storage.Store { return storage.NewInstrumentedStore(s, tp, mp) }
	}
}

// WithStorageReadIdleTimeout sets how long a read of a stored object may wait
// for the bucket to send more of it; zero is the store's default.
func WithStorageReadIdleTimeout(d time.Duration) ClientCacheOption {
	return func(c *ClientCache) { c.opts.readIdle = d }
}

// WithStoragePartSize sets the part size of a cold file's write to storage;
// zero, and anything under S3's 5 MiB minimum, is that minimum.
func WithStoragePartSize(n int64) ClientCacheOption {
	return func(c *ClientCache) { c.opts.partSize = n }
}

// NewClientCache returns a ClientCache using stsSource (kurra's own shared
// AWS identity) to assume each AuthModeAssumeRole tenant's configured role.
func NewClientCache(stsSource STSSource, presignTTL time.Duration, opts ...ClientCacheOption) *ClientCache {
	c := &ClientCache{sts: stsSource, opts: storeOptions{presignTTL: presignTTL}, entries: make(map[string]cachedClient)}
	for _, opt := range opts {
		opt(c)
	}
	return c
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

	raw, err := newStore(ctx, c.sts, c.opts, b)
	if err != nil {
		return nil, fmt.Errorf("bucket: build client for tenant %s: %w", tenantID, err)
	}
	store := raw
	if c.wrap != nil {
		store = c.wrap(raw)
	}

	c.mu.Lock()
	prev, replaced := c.entries[tenantID]
	c.entries[tenantID] = cachedClient{store: store, raw: raw, fingerprint: fp}
	c.mu.Unlock()
	if replaced {
		// Requests still reading through it keep their connections; those
		// go when they next sit idle for the pool's idle timeout.
		closeIdle(prev.raw)
	}
	return store, nil
}

// closeIdle closes the idle connections of a store being discarded.
func closeIdle(s storage.Store) {
	if ic, ok := s.(interface{ CloseIdleConnections() }); ok {
		ic.CloseIdleConnections()
	}
}

func fingerprint(b ResolvedBucket) string {
	return string(b.AuthMode) + "|" + b.Name + "|" + b.Region + "|" + b.Endpoint + "|" + b.PublicEndpoint + "|" + fmt.Sprint(b.ForcePathStyle) + "|" +
		fmt.Sprint(b.AllowPrivateEndpoint) + "|" + b.RoleARN + "|" + b.ExternalID + "|" + b.AccessKeyID + "|" + b.SecretAccessKey + "|" + b.ServiceAccount
}
