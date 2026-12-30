package gcs

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	gcstorage "cloud.google.com/go/storage"
	"google.golang.org/api/iamcredentials/v1"

	"github.com/kurra-dev/kurra/internal/storage"
)

// presignHost is the host every signed URL carries.
const presignHost = "storage.googleapis.com"

// maxPresignTTL is the longest a V4 signed URL may last.
const maxPresignTTL = 7 * 24 * time.Hour

// defaultPresignTTL applies when neither the caller nor Config sets a TTL.
const defaultPresignTTL = 15 * time.Minute

// signFunc signs a V4 string-to-sign as the bucket's service account.
type signFunc func(ctx context.Context, payload []byte) ([]byte, error)

// iamSigner signs through the IAM Credentials API's signBlob, as kurra's own
// identity acting for serviceAccount: there is no private key to sign with
// locally. roles/iam.serviceAccountTokenCreator, which impersonation already
// needs, includes the permission.
func iamSigner(svc *iamcredentials.Service, serviceAccount string) signFunc {
	name := "projects/-/serviceAccounts/" + serviceAccount
	return func(ctx context.Context, payload []byte) ([]byte, error) {
		resp, err := svc.Projects.ServiceAccounts.SignBlob(name, &iamcredentials.SignBlobRequest{
			Payload: base64.StdEncoding.EncodeToString(payload),
		}).Context(ctx).Do()
		if err != nil {
			return nil, fmt.Errorf("sign as %s: %w", serviceAccount, err)
		}
		return base64.StdEncoding.DecodeString(resp.SignedBlob)
	}
}

// CanPresign implements storage.ConditionalPresigner.
func (s *Store) CanPresign() bool { return s.sign != nil }

// PresignGet returns a V4 signed URL for key. Signing is one IAM Credentials
// call; it doesn't check that key exists.
func (s *Store) PresignGet(ctx context.Context, key string, opts storage.PresignOptions) (storage.Presigned, error) {
	if s.sign == nil {
		return storage.Presigned{}, errors.New("storage/gcs: presign: this store has no signer")
	}
	ttl := opts.TTL
	if ttl <= 0 {
		ttl = s.presignTTL
	}
	ttl = max(min(ttl, maxPresignTTL).Round(time.Second), time.Second)
	q := url.Values{}
	if opts.ResponseContentType != "" {
		q.Set("response-content-type", opts.ResponseContentType)
	}
	if opts.ResponseContentDisposition != "" {
		q.Set("response-content-disposition", opts.ResponseContentDisposition)
	}
	// The library signs X-Goog-Expires as whole seconds rounded down from
	// Expires, counted from X-Goog-Date (now, also rounded down): the extra
	// half second makes it ttl, and ExpiresAt is the earliest that can be.
	start := time.Now()
	expiresAt := start.Truncate(time.Second).Add(ttl)
	u, err := gcstorage.SignedURL(s.name, key, &gcstorage.SignedURLOptions{
		GoogleAccessID:  s.serviceAccount,
		SignBytes:       func(b []byte) ([]byte, error) { return s.sign(ctx, b) },
		Method:          http.MethodGet,
		Expires:         start.Add(ttl + 500*time.Millisecond),
		QueryParameters: q,
		Scheme:          gcstorage.SigningSchemeV4,
		Style:           gcstorage.PathStyle(),
	})
	if err != nil {
		return storage.Presigned{}, fmt.Errorf("storage/gcs: presign get %s: %w", key, err)
	}
	return storage.Presigned{URL: u, ExpiresAt: expiresAt, Host: presignHost}, nil
}

// PresignHost is the host this store's signed URLs are signed for.
func (s *Store) PresignHost() string { return presignHost }
