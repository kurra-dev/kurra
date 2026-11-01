// Package s3 is an S3-compatible implementation of storage.Store and
// storage.Presigner, built on the AWS SDK v2. Two constructors share one
// underlying client builder: New for a bucket reached with static
// credentials (or the AWS default chain), such as a self-hosted RustFS, and
// NewAssumeRole for a tenant's own AWS bucket reached through STS
// AssumeRole — see internal/bucket.
//
// Every bucket has two addresses: the endpoint kurra connects to, and an
// optional public endpoint that presigned URLs are signed for, because
// clients may reach storage at a different address than kurra does (an
// in-cluster service name versus an external load balancer).
package s3

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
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

// Assumed-role sessions last roleSessionDuration, the longest every IAM role
// allows by default. A URL signed with a session's credentials stops working
// when the session ends, so an assumed-role store never signs for longer than
// maxAssumedRolePresignTTL, and its credentials are refreshed while they have
// at least the presign TTL plus credentialMargin left.
const (
	roleSessionDuration      = time.Hour
	credentialMargin         = 5 * time.Minute
	maxAssumedRolePresignTTL = roleSessionDuration - 3*credentialMargin
)

// Store is an S3-compatible storage.Store + storage.ConditionalPresigner.
type Store struct {
	client        *awss3.Client
	presignClient *awss3.PresignClient
	uploader      *manager.Uploader       //nolint:staticcheck // deprecated but deliberate — see New's doc comment above the constructor call below
	multipart     manager.UploadAPIClient // what Begin's uploads are sent through
	// commitPartSize is the part size of Begin's uploads (Config.CommitPartSize).
	commitPartSize int64
	bucket         string
	presignTTL     time.Duration
	// maxPresignTTL caps every presign; 0 means no cap beyond S3's own.
	maxPresignTTL time.Duration
	creds         aws.CredentialsProvider
	// credsRefreshWindow is how long before a session ends the credentials
	// cache replaces it. The cache reports Expires that much earlier than
	// the session really ends.
	credsRefreshWindow time.Duration
	// presignHost is the host presigned URLs are signed for.
	presignHost string
	// canPresign is set by a public endpoint: without one nothing says
	// clients can reach the bucket, so downloads stream through kurra.
	canPresign bool
	http       *httpClient
}

// errNoPublicEndpoint refuses a presign on a store without a public endpoint.
var errNoPublicEndpoint = errors.New("storage/s3: the bucket has no public endpoint to presign for")

// maxS3PresignTTL is the longest SigV4 allows a presigned URL to live.
const maxS3PresignTTL = 7 * 24 * time.Hour

// Config is a bucket reached with static credentials: a tenant's
// AuthModeStatic bucket, or a test bucket. AccessKeyID empty means the AWS
// SDK's own default credential chain instead of static credentials.
//
// Endpoint is tenant-supplied for a tenant bucket, so internal/bucket sets
// RestrictEndpointToSafeHosts for it; tests that reach a local RustFS leave
// it false.
type Config struct {
	Bucket         string
	Region         string
	Endpoint       string // custom endpoint (rustfs); empty = real AWS
	ForcePathStyle bool   // required for rustfs

	// PublicEndpoint is the address presigned URLs are signed for, when
	// clients reach the bucket at a different address than kurra does (kurra
	// at http://rustfs.kurra.svc.cluster.local:9000, clients at
	// https://storage.example.com). Signing is local, so kurra never needs
	// to reach it. Empty means the store does not presign, and downloads
	// stream through kurra.
	PublicEndpoint string

	AccessKeyID     string
	SecretAccessKey string

	PresignTTL time.Duration // 0 = defaultPresignTTL

	// ReadIdleTimeout is how long a read of an object may wait for the
	// bucket to send more of it. 0 = defaultReadIdleTimeout; negative = none.
	ReadIdleTimeout time.Duration

	// CommitPartSize is the part size of a write held back until it is
	// committed (storage.Committer), raised where an object needs larger
	// parts to fit. 0 = S3's 5 MiB minimum, as is anything under it.
	CommitPartSize int64

	// RestrictEndpointToSafeHosts routes every S3 call through a client
	// with registry.SafeDialContext and registry.CheckSafeRedirect instead
	// of the shared unguarded pool — the same dial-time/redirect-time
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
	// restriction to registry.PrivateAwareDialContext: RFC1918/ULA
	// targets are allowed, loopback/link-local/metadata still are not.
	// Set only for a bucket an org owner explicitly approved.
	AllowPrivateEndpoint bool
}

// New returns a Store for a bucket reached with static credentials.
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
	return newStore(storeParams{
		bucket: cfg.Bucket, region: cfg.Region, endpoint: cfg.Endpoint, publicEndpoint: cfg.PublicEndpoint,
		forcePathStyle: cfg.ForcePathStyle, creds: provider, presignTTL: cfg.PresignTTL, readIdle: cfg.ReadIdleTimeout,
		commitPartSize: cfg.CommitPartSize,
		network:        storeNetwork{restrict: cfg.RestrictEndpointToSafeHosts, allowPrivate: cfg.AllowPrivateEndpoint},
	}), nil
}

// AssumeRoleConfig is one tenant's cross-account bucket, reached by
// assuming RoleARN (from STSClient's own identity — kurra's own AWS
// compute identity) using ExternalID — see internal/bucket.
type AssumeRoleConfig struct {
	Bucket, Region, RoleARN, ExternalID string
	ForcePathStyle                      bool
	// PublicEndpoint is Config.PublicEndpoint's counterpart, for example an
	// S3 interface VPC endpoint host that in-VPC clients resolve, or AWS's
	// regional endpoint. Empty means the store does not presign.
	PublicEndpoint string

	PresignTTL time.Duration // 0 = defaultPresignTTL; capped at maxAssumedRolePresignTTL
	// ReadIdleTimeout is Config.ReadIdleTimeout.
	ReadIdleTimeout time.Duration
	// CommitPartSize is Config.CommitPartSize.
	CommitPartSize int64
	// STSClient is the interface (not the concrete *sts.Client) so tests
	// can substitute a fake without a network dependency — see
	// s3_test.go. A real *sts.Client satisfies it directly.
	STSClient stscreds.AssumeRoleAPIClient
}

// NewAssumeRole returns a Store backed by an STS-assumed-role session of
// roleSessionDuration. The credentials cache refreshes the session while it
// still has the presign TTL plus credentialMargin left, so no URL is signed
// with credentials that expire before the URL does. Keep the Store alive and
// reuse it (see internal/bucket.ClientCache): a fresh one per request would
// call sts:AssumeRole on every request.
func NewAssumeRole(cfg AssumeRoleConfig) *Store {
	ttl := cfg.PresignTTL
	if ttl <= 0 {
		ttl = defaultPresignTTL
	}
	ttl = min(ttl, maxAssumedRolePresignTTL)
	window := ttl + credentialMargin
	provider := aws.NewCredentialsCache(stscreds.NewAssumeRoleProvider(cfg.STSClient, cfg.RoleARN, func(o *stscreds.AssumeRoleOptions) {
		o.ExternalID = aws.String(cfg.ExternalID)
		o.RoleSessionName = "kurra"
		o.Duration = roleSessionDuration
	}), func(o *aws.CredentialsCacheOptions) {
		o.ExpiryWindow = window
	})
	// The endpoint is AWS's own: RoleARN names a role, not a URL, so there is
	// no tenant-supplied host to restrict.
	return newStore(storeParams{
		bucket: cfg.Bucket, region: cfg.Region, publicEndpoint: cfg.PublicEndpoint,
		forcePathStyle: cfg.ForcePathStyle, creds: provider, presignTTL: ttl, maxPresignTTL: maxAssumedRolePresignTTL,
		credsRefreshWindow: window, readIdle: cfg.ReadIdleTimeout, commitPartSize: cfg.CommitPartSize,
	})
}

// storeNetwork is how newStore restricts the S3 client's outbound dials.
type storeNetwork struct {
	restrict     bool // route through the netguard safe client
	allowPrivate bool // with restrict: permit RFC1918/ULA, still block loopback/metadata
}

type storeParams struct {
	bucket, region, endpoint, publicEndpoint string
	forcePathStyle                           bool
	creds                                    aws.CredentialsProvider
	presignTTL, maxPresignTTL                time.Duration
	credsRefreshWindow                       time.Duration
	readIdle                                 time.Duration
	commitPartSize                           int64
	network                                  storeNetwork
	// client overrides the one network picks, for tests.
	client *httpClient
}

func newStore(p storeParams) *Store {
	presignTTL := p.presignTTL
	if presignTTL <= 0 {
		presignTTL = defaultPresignTTL
	}
	opts := awss3.Options{
		Region:       p.region,
		Credentials:  p.creds,
		UsePathStyle: p.forcePathStyle,
		BaseEndpoint: nilIfEmpty(p.endpoint),
	}
	// A restricted endpoint is re-checked at every dial and redirect, as an
	// upstream fetch is (internal/registry/transport.go): validated only when
	// the config was saved, its DNS could later be re-pointed at a loopback,
	// private or metadata address. See Config.RestrictEndpointToSafeHosts for
	// why this is conditional.
	hc := p.client
	if hc == nil {
		hc = clientFor(p.network)
	}
	readIdle := p.readIdle
	if readIdle == 0 {
		readIdle = defaultReadIdleTimeout
	}
	opts.HTTPClient = hc
	if readIdle > 0 {
		opts.HTTPClient = readDeadline{next: hc, idle: readIdle}
	}
	client := awss3.New(opts)
	presignSource := client
	if p.publicEndpoint != "" && p.publicEndpoint != p.endpoint {
		// Same region, credentials and addressing style as the endpoint, so
		// a URL signed here is valid at the public host. Never dialed.
		presignOpts := opts
		presignOpts.BaseEndpoint = &p.publicEndpoint
		presignSource = awss3.New(presignOpts)
	}
	multipart := abortDetached{client}
	return &Store{
		client:        client,
		presignClient: awss3.NewPresignClient(presignSource),
		// manager.Uploader is deprecated in favor of
		// feature/s3/transfermanager, but still fully supported — its
		// automatic multipart-for-large-streams behavior is exactly what
		// Put needs without buffering a whole artifact in memory, and
		// transfermanager isn't yet as battle-tested. Revisit if/when
		// transfermanager stabilizes.
		uploader:       manager.NewUploader(multipart), //nolint:staticcheck // deprecated but deliberate — see comment above
		multipart:      multipart,
		commitPartSize: p.commitPartSize,
		bucket:         p.bucket,
		presignTTL:     presignTTL,
		maxPresignTTL:  p.maxPresignTTL,
		creds:          p.creds,

		credsRefreshWindow: p.credsRefreshWindow,
		presignHost:        presignHostOf(p),
		canPresign:         p.publicEndpoint != "",
		http:               hc,
	}
}

// CanPresign implements storage.ConditionalPresigner: only a store with a
// public endpoint presigns.
func (s *Store) CanPresign() bool { return s.canPresign }

// CloseIdleConnections closes the store's idle connections, for a store that
// is being discarded. A store on the shared pool leaves it as it is.
func (s *Store) CloseIdleConnections() { s.http.closeIdle() }

// presignHostOf is the host presigned URLs carry: the public endpoint's, else
// the endpoint's, else AWS's regional endpoint.
func presignHostOf(p storeParams) string {
	for _, e := range []string{p.publicEndpoint, p.endpoint} {
		if u, err := url.Parse(e); err == nil && u.Host != "" {
			return u.Host
		}
	}
	region := p.region
	if region == "" {
		region = "us-east-1"
	}
	return "s3." + region + ".amazonaws.com"
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// abortTimeout bounds the abort of a failed multipart upload.
const abortTimeout = 30 * time.Second

// abortDetached sends the abort of a failed multipart upload on a context the
// failure did not cancel. The uploader (and a pending object) aborts on the
// context of the write, and a write fails most often because that context
// ended (a request body that stalled or a client that went away); the abort
// would then fail too and leave the uploaded parts stored.
type abortDetached struct{ manager.UploadAPIClient }

func (a abortDetached) AbortMultipartUpload(ctx context.Context, in *awss3.AbortMultipartUploadInput, opts ...func(*awss3.Options)) (*awss3.AbortMultipartUploadOutput, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), abortTimeout)
	defer cancel()
	return a.UploadAPIClient.AbortMultipartUpload(ctx, in, opts...)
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
		Bucket:      aws.String(s.bucket),
		Key:         aws.String(key),
		Body:        cr,
		ContentType: aws.String(storage.ContentTypeFor(key)),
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
	// The body carries the metadata GetObject returned (storage.InfoReader).
	return storage.InfoBody{ReadCloser: out.Body, Info: storage.ObjectInfo{
		Size:         aws.ToInt64(out.ContentLength),
		ETag:         aws.ToString(out.ETag),
		LastModified: aws.ToTime(out.LastModified),
	}}, nil
}

// GetRange implements storage.RangeGetter with an HTTP Range request.
func (s *Store) GetRange(ctx context.Context, key string, offset int64) (io.ReadCloser, error) {
	in := &awss3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	}
	if offset > 0 {
		in.Range = aws.String(fmt.Sprintf("bytes=%d-", offset))
	}
	out, err := s.client.GetObject(ctx, in)
	if isNotFound(err) {
		return nil, storage.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("storage/s3: get %s from %d: %w", key, offset, err)
	}
	size := aws.ToInt64(out.ContentLength)
	if offset > 0 {
		size = contentRangeTotal(aws.ToString(out.ContentRange))
	}
	return storage.InfoBody{ReadCloser: out.Body, Info: storage.ObjectInfo{
		Size:         size,
		ETag:         aws.ToString(out.ETag),
		LastModified: aws.ToTime(out.LastModified),
	}}, nil
}

// contentRangeTotal is the object size in a Content-Range value ("bytes 5-9/10"), or 0 when it does not say.
func contentRangeTotal(v string) int64 {
	_, total, found := strings.Cut(v, "/")
	if !found {
		return 0
	}
	n, err := strconv.ParseInt(total, 10, 64)
	if err != nil {
		return 0
	}
	return n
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

// uploadCursorSep joins the key and upload-id markers in an upload cursor; no
// S3 key or upload id holds a NUL.
const uploadCursorSep = "\x00"

// ListIncompleteUploads implements storage.UploadSweeper with
// ListMultipartUploads. The cursor carries S3's key and upload-id markers.
func (s *Store) ListIncompleteUploads(ctx context.Context, prefix, cursor string, olderThan time.Time) (storage.UploadPage, error) {
	if prefix == "" {
		return storage.UploadPage{}, storage.ErrEmptyPrefix
	}
	in := &awss3.ListMultipartUploadsInput{
		Bucket:     aws.String(s.bucket),
		Prefix:     aws.String(prefix),
		MaxUploads: aws.Int32(maxKeysPerRequest),
	}
	if key, id, _ := strings.Cut(cursor, uploadCursorSep); key != "" {
		in.KeyMarker = aws.String(key)
		in.UploadIdMarker = nilIfEmpty(id)
	}
	out, err := s.client.ListMultipartUploads(ctx, in)
	if err != nil {
		return storage.UploadPage{}, fmt.Errorf("storage/s3: list uploads under %s: %w", prefix, err)
	}
	var page storage.UploadPage
	for _, u := range out.Uploads {
		key, initiated := aws.ToString(u.Key), aws.ToTime(u.Initiated)
		// The prefix is checked again so a backend that ignores it cannot
		// hand over an upload that is not under it.
		if !strings.HasPrefix(key, prefix) || initiated.IsZero() || !initiated.Before(olderThan) {
			continue
		}
		page.Uploads = append(page.Uploads, storage.IncompleteUpload{Key: key, UploadID: aws.ToString(u.UploadId), Initiated: initiated})
	}
	if aws.ToBool(out.IsTruncated) {
		nextKey, nextID := aws.ToString(out.NextKeyMarker), aws.ToString(out.NextUploadIdMarker)
		if nextKey == "" && len(out.Uploads) > 0 {
			last := out.Uploads[len(out.Uploads)-1]
			nextKey, nextID = aws.ToString(last.Key), aws.ToString(last.UploadId)
		}
		// A marker that does not move would list the same page forever.
		if next := nextKey + uploadCursorSep + nextID; nextKey != "" && next != cursor {
			page.NextCursor = next
		}
	}
	return page, nil
}

// AbortUpload implements storage.UploadSweeper with AbortMultipartUpload.
func (s *Store) AbortUpload(ctx context.Context, key, uploadID string) error {
	_, err := s.client.AbortMultipartUpload(ctx, &awss3.AbortMultipartUploadInput{
		Bucket:   aws.String(s.bucket),
		Key:      aws.String(key),
		UploadId: aws.String(uploadID),
	})
	if err != nil && !isNoSuchUpload(err) {
		return fmt.Errorf("storage/s3: abort upload of %s: %w", key, err)
	}
	return nil
}

// isNoSuchUpload reports an upload that was already completed or aborted.
func isNoSuchUpload(err error) bool {
	var typed *types.NoSuchUpload
	if errors.As(err, &typed) {
		return true
	}
	var apiErr smithy.APIError
	return errors.As(err, &apiErr) && apiErr.ErrorCode() == "NoSuchUpload"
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

// maxSingleCopyBytes is S3's size limit for one CopyObject call. A variable so
// a test can exercise the over-the-limit path without a 5 GiB object.
var maxSingleCopyBytes int64 = 5 << 30

// Copy implements storage.Copier with a server-side CopyObject. An object over
// the single-copy limit is reported as storage.ErrCopyUnsupported.
func (s *Store) Copy(ctx context.Context, src, dst string) error {
	info, err := s.Stat(ctx, src)
	if err != nil {
		return err
	}
	if info.Size > maxSingleCopyBytes {
		return storage.ErrCopyUnsupported
	}
	_, err = s.client.CopyObject(ctx, &awss3.CopyObjectInput{
		Bucket:     aws.String(s.bucket),
		Key:        aws.String(dst),
		CopySource: aws.String(s.bucket + "/" + escapeKey(src)),
	})
	if isNotFound(err) {
		return storage.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("storage/s3: copy %s to %s: %w", src, dst, err)
	}
	return nil
}

// escapeKey URL-encodes each path segment of key, as CopyObject's source
// requires, leaving the separators.
func escapeKey(key string) string {
	parts := strings.Split(key, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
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

// PresignGet implements storage.Presigner. The URL's lifetime is the
// requested TTL (the store's default when unset), capped by the store's
// maximum, and never later than the signing credentials' own expiry.
func (s *Store) PresignGet(ctx context.Context, key string, opts storage.PresignOptions) (storage.Presigned, error) {
	if !s.canPresign {
		return storage.Presigned{}, errNoPublicEndpoint
	}
	ttl := opts.TTL
	if ttl <= 0 {
		ttl = s.presignTTL
	}
	if s.maxPresignTTL > 0 {
		ttl = min(ttl, s.maxPresignTTL)
	}
	ttl = min(ttl, maxS3PresignTTL)

	now := time.Now()
	expiresAt := now.Add(ttl)
	if s.creds != nil {
		creds, err := s.creds.Retrieve(ctx)
		if err != nil {
			return storage.Presigned{}, fmt.Errorf("storage/s3: presign get %s: credentials: %w", key, err)
		}
		// The cache's Expires is the refresh point; the session really ends
		// a refresh window later.
		if sessionEnd := creds.Expires.Add(s.credsRefreshWindow); creds.CanExpire && sessionEnd.Before(expiresAt) {
			expiresAt = sessionEnd
			ttl = time.Until(expiresAt)
		}
		if ttl <= 0 {
			return storage.Presigned{}, fmt.Errorf("storage/s3: presign get %s: signing credentials have expired", key)
		}
	}

	input := &awss3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	}
	if opts.ResponseContentType != "" {
		input.ResponseContentType = aws.String(opts.ResponseContentType)
	}
	if opts.ResponseContentDisposition != "" {
		input.ResponseContentDisposition = aws.String(opts.ResponseContentDisposition)
	}
	req, err := s.presignClient.PresignGetObject(ctx, input, awss3.WithPresignExpires(ttl))
	if err != nil {
		return storage.Presigned{}, fmt.Errorf("storage/s3: presign get %s: %w", key, err)
	}
	return storage.Presigned{URL: req.URL, ExpiresAt: expiresAt, Host: s.presignHost}, nil
}

// PresignHost is the host this store's presigned URLs are signed for.
func (s *Store) PresignHost() string { return s.presignHost }

var (
	_ storage.Store                = (*Store)(nil)
	_ storage.ConditionalPresigner = (*Store)(nil)
	_ storage.BucketChecker        = (*Store)(nil)
	_ storage.PrefixStore          = (*Store)(nil)
	_ storage.RangeGetter          = (*Store)(nil)
	_ storage.Copier               = (*Store)(nil)
	_ storage.UploadSweeper        = (*Store)(nil)
	_ storage.Committer            = (*Store)(nil)
)
