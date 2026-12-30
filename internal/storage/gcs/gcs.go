// Package gcs is a Google Cloud Storage implementation of storage.Store,
// reached by impersonating a service account from kurra's own Google
// credentials (Application Default Credentials). Objects are read and
// written through the Cloud Storage client; writes held back until commit
// (storage.Committer) go through GCS's XML multipart API, which takes parts
// concurrently and in any order as the contract requires.
//
// Signed URLs are V4 URLs signed through the IAM Credentials API as the same
// service account (presign.go).
package gcs

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	gcstorage "cloud.google.com/go/storage"
	"golang.org/x/oauth2"
	"golang.org/x/sync/errgroup"
	"google.golang.org/api/iamcredentials/v1"
	"google.golang.org/api/impersonate"
	"google.golang.org/api/iterator"
	"google.golang.org/api/option"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
)

// readWriteScope is the OAuth scope the impersonated token carries.
const readWriteScope = "https://www.googleapis.com/auth/devstorage.read_write"

// xmlEndpoint is GCS's XML API, used for multipart uploads.
const xmlEndpoint = "https://storage.googleapis.com"

// defaultReadIdleTimeout is how long a read may wait for GCS to send more.
const defaultReadIdleTimeout = 30 * time.Second

// tokenLifetime is how long an impersonated access token lasts.
const tokenLifetime = time.Hour

// Config is one tenant's GCS bucket.
type Config struct {
	Bucket string
	// ServiceAccount is the email of the service account to impersonate.
	ServiceAccount string
	// CommitPartSize is the part size of a write held back until it is
	// committed. 0, or anything under GCS's 5 MiB minimum, means 5 MiB.
	CommitPartSize int64
	// ReadIdleTimeout is how long a read may wait for more of an object.
	// 0 = defaultReadIdleTimeout; negative = none.
	ReadIdleTimeout time.Duration
	// PresignTTL is how long a signed URL lasts when the caller doesn't say;
	// 0 = defaultPresignTTL. Capped at V4's 7 days.
	PresignTTL time.Duration
}

// Store is a GCS storage.Store.
type Store struct {
	client         *gcstorage.Client
	bucket         *gcstorage.BucketHandle
	name           string
	xml            *xmlAPI
	commitPartSize int64
	serviceAccount string
	presignTTL     time.Duration
	// sign is nil for a store that can't presign.
	sign signFunc
}

// New returns a Store for cfg's bucket, reached as cfg.ServiceAccount. It
// makes no request: the first token is fetched on first use.
func New(ctx context.Context, cfg Config) (*Store, error) {
	if cfg.Bucket == "" || cfg.ServiceAccount == "" {
		return nil, errors.New("storage/gcs: bucket and service account are required")
	}
	ts, err := impersonate.CredentialsTokenSource(context.WithoutCancel(ctx), impersonate.CredentialsConfig{
		TargetPrincipal: cfg.ServiceAccount,
		Scopes:          []string{readWriteScope},
		Lifetime:        tokenLifetime,
	})
	if err != nil {
		return nil, fmt.Errorf("storage/gcs: impersonate %s: %w", cfg.ServiceAccount, err)
	}
	hc := &http.Client{Transport: idleReads(&oauth2.Transport{Source: ts, Base: http.DefaultTransport.(*http.Transport).Clone()}, cfg.ReadIdleTimeout)}
	// signBlob runs as kurra's own identity, not the impersonated token.
	iam, err := iamcredentials.NewService(context.WithoutCancel(ctx))
	if err != nil {
		return nil, fmt.Errorf("storage/gcs: iam credentials client: %w", err)
	}
	s, err := newStore(ctx, cfg, hc, xmlEndpoint, option.WithHTTPClient(hc))
	if err != nil {
		return nil, err
	}
	s.sign = iamSigner(iam, cfg.ServiceAccount)
	return s, nil
}

// newStore builds a Store whose JSON API calls use opts and whose XML API
// calls go to xmlBase through hc.
func newStore(ctx context.Context, cfg Config, hc *http.Client, xmlBase string, opts ...option.ClientOption) (*Store, error) {
	client, err := gcstorage.NewClient(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("storage/gcs: client: %w", err)
	}
	return &Store{
		client:         client,
		bucket:         client.Bucket(cfg.Bucket),
		name:           cfg.Bucket,
		xml:            &xmlAPI{base: xmlBase, bucket: cfg.Bucket, http: hc},
		commitPartSize: commitPartSizeOr(cfg.CommitPartSize),
		serviceAccount: cfg.ServiceAccount,
		presignTTL:     cmp.Or(cfg.PresignTTL, defaultPresignTTL),
	}, nil
}

// idleReads gives every GET response body a rolling read deadline.
func idleReads(next http.RoundTripper, idle time.Duration) http.RoundTripper {
	if idle == 0 {
		idle = defaultReadIdleTimeout
	}
	if idle < 0 {
		return next
	}
	return roundTripFunc(func(req *http.Request) (*http.Response, error) {
		resp, err := next.RoundTrip(req)
		if err == nil && req.Method == http.MethodGet {
			resp.Body = registry.NewIdleBody(resp.Body, idle, storage.ErrReadStalled)
		}
		return resp, err
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// CloseIdleConnections closes the store's idle connections, for a store that
// is being discarded. Reads still in flight keep theirs.
func (s *Store) CloseIdleConnections() { s.xml.http.CloseIdleConnections() }

// etagOf is an object's ETag: its generation, which changes on every write
// and is reported the same way by every read, list and commit.
func etagOf(generation int64) string {
	return `"` + strconv.FormatInt(generation, 10) + `"`
}

func infoOf(a *gcstorage.ObjectAttrs) storage.ObjectInfo {
	return storage.ObjectInfo{Size: a.Size, ETag: etagOf(a.Generation), LastModified: a.Updated}
}

func isNotFound(err error) bool {
	return errors.Is(err, gcstorage.ErrObjectNotExist)
}

// Put implements storage.Store. The object appears only when the upload
// finishes; a failed write cancels it, leaving nothing at key.
func (s *Store) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	w := s.bucket.Object(key).NewWriter(ctx)
	w.ContentType = storage.ContentTypeFor(key)
	n, err := io.Copy(w, r)
	if err != nil {
		cancel()
		_ = w.Close()
		return n, fmt.Errorf("storage/gcs: put %s: %w", key, err)
	}
	if err := w.Close(); err != nil {
		return n, fmt.Errorf("storage/gcs: put %s: %w", key, err)
	}
	return n, nil
}

// Get implements storage.Store.
func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	return s.GetRange(ctx, key, 0)
}

// GetRange implements storage.RangeGetter.
func (s *Store) GetRange(ctx context.Context, key string, offset int64) (io.ReadCloser, error) {
	r, err := s.bucket.Object(key).NewRangeReader(ctx, offset, -1)
	if isNotFound(err) {
		return nil, storage.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("storage/gcs: get %s from %d: %w", key, offset, err)
	}
	return storage.InfoBody{ReadCloser: r, Info: storage.ObjectInfo{
		Size: r.Attrs.Size, ETag: etagOf(r.Attrs.Generation), LastModified: r.Attrs.LastModified,
	}}, nil
}

// Exists implements storage.Store.
func (s *Store) Exists(ctx context.Context, key string) (bool, error) {
	_, err := s.Stat(ctx, key)
	if errors.Is(err, storage.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// Stat implements storage.Stater.
func (s *Store) Stat(ctx context.Context, key string) (storage.ObjectInfo, error) {
	a, err := s.bucket.Object(key).Attrs(ctx)
	if isNotFound(err) {
		return storage.ObjectInfo{}, storage.ErrNotFound
	}
	if err != nil {
		return storage.ObjectInfo{}, fmt.Errorf("storage/gcs: stat %s: %w", key, err)
	}
	return infoOf(a), nil
}

// Delete implements storage.Store; a missing key is not an error.
func (s *Store) Delete(ctx context.Context, key string) error {
	err := s.bucket.Object(key).Delete(ctx)
	if err != nil && !isNotFound(err) {
		return fmt.Errorf("storage/gcs: delete %s: %w", key, err)
	}
	return nil
}

// BucketExists implements storage.BucketChecker by listing at most one
// object, which needs only storage.objects.list.
func (s *Store) BucketExists(ctx context.Context) error {
	it := s.bucket.Objects(ctx, &gcstorage.Query{})
	it.PageInfo().MaxSize = 1
	if _, err := it.Next(); err != nil && !errors.Is(err, iterator.Done) {
		return fmt.Errorf("storage/gcs: bucket %s: %w", s.name, err)
	}
	return nil
}

// maxKeysPerPage is the most objects one list page holds.
const maxKeysPerPage = 1000

// ListPrefix implements storage.PrefixStore; the cursor is GCS's page token.
func (s *Store) ListPrefix(ctx context.Context, prefix, cursor string, limit int) (storage.PrefixPage, error) {
	if prefix == "" {
		return storage.PrefixPage{}, storage.ErrEmptyPrefix
	}
	if limit <= 0 || limit > maxKeysPerPage {
		limit = maxKeysPerPage
	}
	q := &gcstorage.Query{Prefix: prefix}
	if err := q.SetAttrSelection([]string{"Name", "Size", "Generation", "Updated"}); err != nil {
		return storage.PrefixPage{}, err
	}
	var attrs []*gcstorage.ObjectAttrs
	next, err := iterator.NewPager(s.bucket.Objects(ctx, q), limit, cursor).NextPage(&attrs)
	if err != nil {
		return storage.PrefixPage{}, fmt.Errorf("storage/gcs: list %s: %w", prefix, err)
	}
	page := storage.PrefixPage{Objects: make([]storage.ListedObject, len(attrs)), NextCursor: next}
	for i, a := range attrs {
		page.Objects[i] = storage.ListedObject{Key: a.Name, ObjectInfo: infoOf(a)}
	}
	return page, nil
}

// deletesInFlight bounds DeletePrefix's concurrent deletes: GCS has no
// batch delete.
const deletesInFlight = 16

// DeletePrefix implements storage.PrefixStore. It always lists from the
// start: deleted keys drop out of the listing.
func (s *Store) DeletePrefix(ctx context.Context, prefix string) (int, error) {
	if prefix == "" {
		return 0, storage.ErrEmptyPrefix
	}
	deleted := 0
	for {
		page, err := s.ListPrefix(ctx, prefix, "", maxKeysPerPage)
		if err != nil {
			return deleted, err
		}
		if len(page.Objects) == 0 {
			return deleted, nil
		}
		var mu sync.Mutex
		g, gctx := errgroup.WithContext(ctx)
		g.SetLimit(deletesInFlight)
		for _, o := range page.Objects {
			g.Go(func() error {
				if err := s.Delete(gctx, o.Key); err != nil {
					return err
				}
				mu.Lock()
				deleted++
				mu.Unlock()
				return nil
			})
		}
		if err := g.Wait(); err != nil {
			return deleted, err
		}
	}
}

// Copy implements storage.Copier with a server-side rewrite, which has no
// size limit.
func (s *Store) Copy(ctx context.Context, src, dst string) error {
	_, err := s.bucket.Object(dst).CopierFrom(s.bucket.Object(src)).Run(ctx)
	if isNotFound(err) {
		return storage.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("storage/gcs: copy %s to %s: %w", src, dst, err)
	}
	return nil
}

var (
	_ storage.Store         = (*Store)(nil)
	_ storage.BucketChecker = (*Store)(nil)
	_ storage.PrefixStore   = (*Store)(nil)
	_ storage.RangeGetter   = (*Store)(nil)
	_ storage.Stater        = (*Store)(nil)
	_ storage.Copier        = (*Store)(nil)
	_ storage.UploadSweeper = (*Store)(nil)
	_ storage.Committer     = (*Store)(nil)

	_ storage.ConditionalPresigner = (*Store)(nil)
)
