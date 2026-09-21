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
type Config struct {
	Bucket         string
	Region         string
	Endpoint       string // custom endpoint (rustfs); empty = real AWS
	ForcePathStyle bool   // required for rustfs

	AccessKeyID     string
	SecretAccessKey string

	PresignTTL time.Duration // 0 = defaultPresignTTL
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
	return newStore(cfg.Bucket, cfg.Region, cfg.Endpoint, cfg.ForcePathStyle, provider, cfg.PresignTTL), nil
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
	return newStore(cfg.Bucket, cfg.Region, "", cfg.ForcePathStyle, provider, cfg.PresignTTL)
}

func newStore(bucket, region, endpoint string, forcePathStyle bool, creds aws.CredentialsProvider, presignTTL time.Duration) *Store {
	if presignTTL <= 0 {
		presignTTL = defaultPresignTTL
	}
	client := awss3.New(awss3.Options{
		Region:       region,
		Credentials:  creds,
		UsePathStyle: forcePathStyle,
		BaseEndpoint: nilIfEmpty(endpoint),
	})
	return &Store{
		client:        client,
		presignClient: awss3.NewPresignClient(client),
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
)
