// Package s3 is an S3-compatible implementation of storage.Store and
// storage.Presigner, built on the AWS SDK v2. Two constructors share one
// underlying client builder: New for an operator-level default backend
// (static credentials or the AWS default chain; a custom endpoint +
// path-style addressing for rustfs/local dev), NewAssumeRole for a
// tenant's own cross-account bucket reached via STS AssumeRole — see
// internal/bucket. See the architecture doc.
package s3

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
)

// defaultPresignTTL applies when a Config/AssumeRoleConfig leaves
// PresignTTL unset.
const defaultPresignTTL = 15 * time.Minute

// Store is an S3-compatible storage.Store + storage.Presigner.
type Store struct {
	client        *awss3.Client
	presignClient *awss3.PresignClient
	uploader      *manager.Uploader //nolint:staticcheck // deprecated but deliberate — see New's doc comment above the constructor call below
	bucket        string
	presignTTL    time.Duration
}

// Config is the operator-level default backend — one fixed bucket/
// endpoint/credential set, e.g. local rustfs or a single self-hosted
// bucket. AccessKeyID empty means the AWS SDK's own default credential
// chain instead of static credentials.
//
// This same Config/New is also used for a TENANT's own AuthModeStatic
// bucket (internal/bucket.newStore) — Endpoint there is tenant-supplied,
// not operator-set, so RestrictEndpointToSafeHosts must be true for that
// caller. An operator-level default backend's Endpoint is trusted config
// (this repo's own threat model treats env-var/CLI-flag-sourced values
// as trusted) and routinely names something netguard would otherwise
// reject outright — host.docker.internal or localhost in local
// dev/self-hosted docker-compose (see deploy/docker-compose.dev.yml's
// KURRA_S3_ENDPOINT) — so it must stay false there. See
// RestrictEndpointToSafeHosts's own doc for what setting it actually
// does and why.
type Config struct {
	Bucket         string
	Region         string
	Endpoint       string // custom endpoint (rustfs); empty = real AWS
	ForcePathStyle bool   // required for rustfs

	// PublicEndpoint is what presigned URLs are signed against when
	// clients reach the bucket at a different address than kurra does
	// (kurra at http://rustfs:9000, a desktop at http://localhost:9000).
	// Presigning is local — kurra never dials it. Empty means Endpoint.
	PublicEndpoint string

	AccessKeyID     string
	SecretAccessKey string

	PresignTTL time.Duration // 0 = defaultPresignTTL

	// RestrictEndpointToSafeHosts routes every S3 call through
	// registry.NewUpstreamHTTPClient() instead of the AWS SDK's own
	// default transport — the same dial-time/redirect-time
	// netguard.IsSafeHost(Context) re-validation every ecosystem
	// adapter's outbound fetch already goes through (see
	// internal/registry/transport.go), closing a DNS-rebinding gap a
	// one-time config-write-time check alone leaves open (security-audit
	// Finding 4, 2026-09-28): Endpoint validated safe when a tenant
	// configures their bucket, then re-pointed via DNS to a loopback/
	// private/metadata address before the next request. Set true only
	// for a tenant-supplied Endpoint (internal/bucket's AuthModeStatic
	// path) — never for the operator-level default backend, whose
	// Endpoint this repo's threat model already trusts and which
	// legitimately names a literal netguard-blocked hostname in local
	// dev/self-hosted deployments.
	RestrictEndpointToSafeHosts bool

	// AllowPrivateEndpoint, with RestrictEndpointToSafeHosts, relaxes the
	// restriction to registry.NewPrivateAwareHTTPClient: RFC1918/ULA
	// targets are allowed, loopback/link-local/metadata still are not.
	// Set only for a bucket an org owner explicitly approved.
	AllowPrivateEndpoint bool
}

// New returns a Store for the operator-level default backend.
func New(ctx context.Context, cfg Config) (*Store, error) {
	var provider aws.CredentialsProvider
	if cfg.AccessKeyID != "" {
		provider = credentials.NewStaticCredentialsProvider(cfg.AccessKeyID, cfg.SecretAccessKey, "")
	} else {
		awsCfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(cfg.Region))
		if err != nil {
			return nil, fmt.Errorf("storage/s3: load default AWS config: %w", err)
		}
		provider = awsCfg.Credentials
	}
	return newStore(cfg.Bucket, cfg.Region, cfg.Endpoint, cfg.ForcePathStyle, provider, cfg.PresignTTL, storeNetwork{restrict: cfg.RestrictEndpointToSafeHosts, allowPrivate: cfg.AllowPrivateEndpoint}, cfg.PublicEndpoint), nil
}

// AssumeRoleConfig is one tenant's cross-account bucket, reached by
// assuming RoleARN (from STSClient's own identity — kurra's own AWS
// compute identity) using ExternalID — see internal/bucket.
type AssumeRoleConfig struct {
	Bucket, Region, RoleARN, ExternalID string
	ForcePathStyle                      bool

	PresignTTL time.Duration // 0 = defaultPresignTTL
	// STSClient is the interface (not the concrete *sts.Client) so tests
	// can substitute a fake without a network dependency — see
	// s3_test.go. A real *sts.Client satisfies it directly.
	STSClient stscreds.AssumeRoleAPIClient
}

// NewAssumeRole returns a Store backed by an STS-assumed-role session.
// Credentials are wrapped in aws.NewCredentialsCache, which the AWS SDK
// itself refreshes ahead of expiry — this Store must be kept alive and
// reused across requests (see internal/bucket.ClientCache) to get that
// benefit; constructing a fresh one per request would re-call
// sts:AssumeRole on nearly every call.
func NewAssumeRole(cfg AssumeRoleConfig) *Store {
	provider := aws.NewCredentialsCache(stscreds.NewAssumeRoleProvider(cfg.STSClient, cfg.RoleARN, func(o *stscreds.AssumeRoleOptions) {
		o.ExternalID = aws.String(cfg.ExternalID)
		o.RoleSessionName = "kurra"
	}))
	// No Endpoint here at all (always ""/real AWS's own endpoint
	// resolution) — RoleARN/ExternalID name an IAM role, not a URL, so
	// there's no tenant-supplied host to restrict; see
	// Config.RestrictEndpointToSafeHosts's doc for the case that does
	// need it.
	return newStore(cfg.Bucket, cfg.Region, "", cfg.ForcePathStyle, provider, cfg.PresignTTL, storeNetwork{}, "")
}

// storeNetwork is how newStore restricts the S3 client's outbound dials.
type storeNetwork struct {
	restrict     bool // route through the netguard safe client
	allowPrivate bool // with restrict: permit RFC1918/ULA, still block loopback/metadata
}

func newStore(bucket, region, endpoint string, forcePathStyle bool, creds aws.CredentialsProvider, presignTTL time.Duration, network storeNetwork, publicEndpoint string) *Store {
	if presignTTL <= 0 {
		presignTTL = defaultPresignTTL
	}
	opts := awss3.Options{
		Region:       region,
		Credentials:  creds,
		UsePathStyle: forcePathStyle,
		BaseEndpoint: nilIfEmpty(endpoint),
	}
	if network.restrict {
		// Security-audit Finding 4 (2026-09-28): without this, the AWS
		// SDK's default transport dials endpoint fresh, with no
		// netguard involvement at all — validated only once, at
		// config-write time (internal/api/bucket.go's IsSafeUpstreamURL)
		// — a classic DNS-rebinding gap: point Endpoint at a hostname
		// that resolves publicly when the config is saved, then
		// re-point DNS to an internal/loopback/metadata address, and
		// every later S3 operation connects there with zero re-check.
		// registry.NewUpstreamHTTPClient() is the same dial-time/
		// redirect-time netguard.IsSafeHost(Context) re-validation every
		// ecosystem adapter's outbound fetch already goes through (see
		// internal/registry/transport.go) — sharing it here closes the
		// same class of gap. Deliberately the base
		// (non-org-allowlist-aware) safe client, not
		// netguard.IsSafeHostContext: a tenant's own object-storage
		// endpoint is essentially never a legitimate private-network
		// target the way an org's internal artifact registry can be, so
		// this never needs the org private-network allowlist bypass. See
		// Config.RestrictEndpointToSafeHosts's doc for why this is
		// conditional rather than always-on — the operator-level default
		// backend shares this same constructor and must NOT get this
		// restriction.
		opts.HTTPClient = registry.NewUpstreamHTTPClient()
		if network.allowPrivate {
			opts.HTTPClient = registry.NewPrivateAwareHTTPClient()
		}
	}
	client := awss3.New(opts)
	presignSource := client
	if publicEndpoint != "" && publicEndpoint != endpoint {
		presignOpts := opts
		presignOpts.BaseEndpoint = &publicEndpoint
		presignSource = awss3.New(presignOpts)
	}
	return &Store{
		client:        client,
		presignClient: awss3.NewPresignClient(presignSource),
		// manager.Uploader is deprecated in favor of
		// feature/s3/transfermanager, but still fully supported — its
		// automatic multipart-for-large-streams behavior is exactly what
		// Put needs without buffering a whole artifact in memory, and
		// transfermanager isn't yet as battle-tested. Revisit if/when
		// transfermanager stabilizes.
		uploader:   manager.NewUploader(client), //nolint:staticcheck // deprecated but deliberate — see comment above
		bucket:     bucket,
		presignTTL: presignTTL,
	}
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// countingReader wraps r, counting bytes read — so Put can still report
// (int64, error) the way storage.Store promises, even though the actual
// upload happens inside manager.Uploader.
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// Put implements storage.Store. S3's own atomicity — an object doesn't
// exist under key until the (possibly multipart) upload completes — gives
// a "never observe a partial write" guarantee for free.
func (s *Store) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	cr := &countingReader{r: r}
	_, err := s.uploader.Upload(ctx, &awss3.PutObjectInput{ //nolint:staticcheck // deprecated but deliberate — see New's doc comment
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
		Body:   cr,
	})
	if err != nil {
		return cr.n, fmt.Errorf("storage/s3: put %s: %w", key, err)
	}
	return cr.n, nil
}

// Get implements storage.Store.
func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	out, err := s.client.GetObject(ctx, &awss3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	if isNotFound(err) {
		return nil, storage.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("storage/s3: get %s: %w", key, err)
	}
	return out.Body, nil
}

// BucketExists implements storage.BucketChecker — see its doc on why this,
// not Store.Exists against some probe key, is the real connectivity check
// for the bucket itself.
func (s *Store) BucketExists(ctx context.Context) error {
	_, err := s.client.HeadBucket(ctx, &awss3.HeadBucketInput{
		Bucket: aws.String(s.bucket),
	})
	if err != nil {
		return fmt.Errorf("storage/s3: head bucket %s: %w", s.bucket, err)
	}
	return nil
}

// Exists implements storage.Store.
func (s *Store) Exists(ctx context.Context, key string) (bool, error) {
	_, err := s.client.HeadObject(ctx, &awss3.HeadObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	if isNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("storage/s3: head %s: %w", key, err)
	}
	return true, nil
}

// Stat implements storage.Stater.
func (s *Store) Stat(ctx context.Context, key string) (storage.ObjectInfo, error) {
	out, err := s.client.HeadObject(ctx, &awss3.HeadObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	if isNotFound(err) {
		return storage.ObjectInfo{}, storage.ErrNotFound
	}
	if err != nil {
		return storage.ObjectInfo{}, fmt.Errorf("storage/s3: head %s: %w", key, err)
	}
	return storage.ObjectInfo{
		Size:         aws.ToInt64(out.ContentLength),
		ETag:         aws.ToString(out.ETag),
		LastModified: aws.ToTime(out.LastModified),
	}, nil
}

// maxKeysPerRequest is S3's cap for both ListObjectsV2 and DeleteObjects.
const maxKeysPerRequest = 1000

// ListPrefix implements storage.PrefixStore; the cursor is S3's
// continuation token.
func (s *Store) ListPrefix(ctx context.Context, prefix, cursor string, limit int) (storage.PrefixPage, error) {
	if prefix == "" {
		return storage.PrefixPage{}, storage.ErrEmptyPrefix
	}
	if limit <= 0 || limit > maxKeysPerRequest {
		limit = maxKeysPerRequest
	}
	out, err := s.client.ListObjectsV2(ctx, &awss3.ListObjectsV2Input{
		Bucket:            aws.String(s.bucket),
		Prefix:            aws.String(prefix),
		MaxKeys:           aws.Int32(int32(limit)),
		ContinuationToken: nilIfEmpty(cursor),
	})
	if err != nil {
		return storage.PrefixPage{}, fmt.Errorf("storage/s3: list %s: %w", prefix, err)
	}
	page := storage.PrefixPage{Objects: make([]storage.ListedObject, len(out.Contents))}
	for i, o := range out.Contents {
		page.Objects[i] = storage.ListedObject{
			Key: aws.ToString(o.Key),
			ObjectInfo: storage.ObjectInfo{
				Size:         aws.ToInt64(o.Size),
				ETag:         aws.ToString(o.ETag),
				LastModified: aws.ToTime(o.LastModified),
			},
		}
	}
	if aws.ToBool(out.IsTruncated) {
		page.NextCursor = aws.ToString(out.NextContinuationToken)
	}
	return page, nil
}

// DeletePrefix implements storage.PrefixStore, deleting in batches of
// maxKeysPerRequest as it lists. It always lists from the start: deleted
// keys drop out of the listing, so no continuation token is carried.
func (s *Store) DeletePrefix(ctx context.Context, prefix string) (int, error) {
	if prefix == "" {
		return 0, storage.ErrEmptyPrefix
	}
	deleted := 0
	for {
		page, err := s.ListPrefix(ctx, prefix, "", maxKeysPerRequest)
		if err != nil {
			return deleted, err
		}
		if len(page.Objects) == 0 {
			return deleted, nil
		}
		ids := make([]types.ObjectIdentifier, len(page.Objects))
		for i, o := range page.Objects {
			ids[i] = types.ObjectIdentifier{Key: aws.String(o.Key)}
		}
		out, err := s.client.DeleteObjects(ctx, &awss3.DeleteObjectsInput{
			Bucket: aws.String(s.bucket),
			Delete: &types.Delete{Objects: ids, Quiet: aws.Bool(true)},
		})
		if err != nil {
			return deleted, fmt.Errorf("storage/s3: delete under %s: %w", prefix, err)
		}
		if len(out.Errors) > 0 {
			e := out.Errors[0]
			return deleted + len(ids) - len(out.Errors), fmt.Errorf("storage/s3: delete %s: %s: %s", aws.ToString(e.Key), aws.ToString(e.Code), aws.ToString(e.Message))
		}
		deleted += len(ids)
	}
}

// Delete implements storage.Store. S3 already treats deleting a missing
// key as success, matching Store's contract with no extra handling.
func (s *Store) Delete(ctx context.Context, key string) error {
	_, err := s.client.DeleteObject(ctx, &awss3.DeleteObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return fmt.Errorf("storage/s3: delete %s: %w", key, err)
	}
	return nil
}

// isNotFound covers both GetObject's typed *types.NoSuchKey and
// HeadObject's typed *types.NotFound, plus a generic smithy APIError
// carrying either code — some S3-compatible backends (depending on
// version/config) don't always return the specific typed error the
// real AWS API does.
func isNotFound(err error) bool {
	if err == nil {
		return false
	}
	var noSuchKey *types.NoSuchKey
	if errors.As(err, &noSuchKey) {
		return true
	}
	var notFound *types.NotFound
	if errors.As(err, &notFound) {
		return true
	}
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode() {
		case "NoSuchKey", "NotFound":
			return true
		}
	}
	return false
}

// PresignGet implements storage.Presigner.
func (s *Store) PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error) {
	if ttl <= 0 {
		ttl = s.presignTTL
	}
	req, err := s.presignClient.PresignGetObject(ctx, &awss3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	}, awss3.WithPresignExpires(ttl))
	if err != nil {
		return "", fmt.Errorf("storage/s3: presign get %s: %w", key, err)
	}
	return req.URL, nil
}

// PresignPut implements storage.Presigner. When sha256Hex is non-empty,
// the presigned request is bound to that checksum via S3's own
// server-side checksum enforcement (SHA-256), so a mismatched upload is
// rejected by the bucket itself — kurra never reads the bytes back to
// verify them, which would erase the egress savings presigning exists
// for.
func (s *Store) PresignPut(ctx context.Context, key string, ttl time.Duration, sha256Hex string) (string, error) {
	if ttl <= 0 {
		ttl = s.presignTTL
	}
	input := &awss3.PutObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	}
	if sha256Hex != "" {
		sum, err := hexToBase64(sha256Hex)
		if err != nil {
			return "", fmt.Errorf("storage/s3: presign put %s: %w", key, err)
		}
		input.ChecksumAlgorithm = types.ChecksumAlgorithmSha256
		input.ChecksumSHA256 = aws.String(sum)
	}
	req, err := s.presignClient.PresignPutObject(ctx, input, awss3.WithPresignExpires(ttl))
	if err != nil {
		return "", fmt.Errorf("storage/s3: presign put %s: %w", key, err)
	}
	return req.URL, nil
}

// hexToBase64 converts a lowercase-hex SHA-256 digest (as found in an OCI
// "sha256:<hex>" reference) into the base64 encoding S3's
// ChecksumSHA256/x-amz-checksum-sha256 field expects.
func hexToBase64(sha256Hex string) (string, error) {
	raw, err := hex.DecodeString(sha256Hex)
	if err != nil {
		return "", fmt.Errorf("decode sha256 hex: %w", err)
	}
	return base64.StdEncoding.EncodeToString(raw), nil
}

var (
	_ storage.Store         = (*Store)(nil)
	_ storage.Presigner     = (*Store)(nil)
	_ storage.BucketChecker = (*Store)(nil)
	_ storage.PrefixStore   = (*Store)(nil)
)
