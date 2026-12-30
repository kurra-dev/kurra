package bucket

import (
	"context"
	"errors"
	"time"

	"github.com/kurra-dev/kurra/internal/storage"
)

// ProbeTTL is how long the public-endpoint probe URL stays valid.
const ProbeTTL = 10 * time.Minute

// Errors a connection test or a marker check reports about ownership.
var (
	// ErrMarkerMismatch means the bucket's ownership marker names another
	// tenant.
	ErrMarkerMismatch = errors.New("bucket: this bucket belongs to another kurra tenant")
	// ErrMarkerMissing means the bucket has no ownership marker, so it is
	// not the bucket this tenant has been using.
	ErrMarkerMissing = errors.New("bucket: this bucket has no kurra ownership marker")
)

// PublicStatus is the outcome of the public-endpoint check.
type PublicStatus string //@name BucketPublicEndpointStatus

// Public-endpoint check outcomes. kurra never fetches the public address: the
// network between kurra and clients is not kurra's to judge, so a probe URL is
// signed for an admin to try from a client network.
const (
	PublicSigned        PublicStatus = "signed"
	PublicError         PublicStatus = "error"
	PublicNotChecked    PublicStatus = "not_checked"
	PublicCannotPresign PublicStatus = "cannot_presign"
)

// PublicCheck is the public-endpoint check: a probe URL presigned for the
// public endpoint, which an admin can fetch from a client network.
type PublicCheck struct {
	Status PublicStatus
	// Host is the host the probe URL was signed for.
	Host string
	// Detail is the reason behind an error.
	Detail string
	// ProbeURL is a presigned GET of the ownership marker, valid until
	// ProbeExpiresAt. It answers 200 from any network that can reach
	// storage.
	ProbeURL       string
	ProbeExpiresAt time.Time
}

// TestResult is a connection test of a tenant's saved bucket config.
type TestResult struct {
	// EndpointErr is nil when kurra reached the bucket through its endpoint,
	// read it, and holds its ownership marker.
	EndpointErr error
	// CanPresign reports whether the bucket's store mints presigned URLs.
	CanPresign bool
	Public     PublicCheck
}

// Tester verifies a tenant's bucket config actually works — the backing
// piece for the admin console's "Test connection" action. Deliberately
// separate from ClientCache: a probe must never perturb (or be served stale
// from) the persistent client a real request path is relying on. Every call
// builds and discards its own client.
type Tester interface {
	// Test checks b for tenantID: the bucket exists and can be read through
	// its endpoint; its ownership marker is this tenant's (written on the
	// first successful test); and a probe URL is presigned for the public
	// endpoint. For AuthModeAssumeRole it assumes the role first.
	Test(ctx context.Context, tenantID string, b ResolvedBucket) TestResult

	// VerifyClaim returns nil only if b's claim object (ClaimKey) names
	// tenantID. Only AuthModeGCPServiceAccount buckets carry one.
	VerifyClaim(ctx context.Context, tenantID string, b ResolvedBucket) error

	// VerifyMarker reads b's ownership marker through b's own settings and
	// returns nil only if it names tenantID — proof that changed connection
	// settings still reach the same bucket.
	VerifyMarker(ctx context.Context, tenantID string, b ResolvedBucket) error
}

type tester struct {
	sts        STSSource
	presignTTL time.Duration
}

// NewTester returns a Tester using stsSource — the same shared AWS identity
// ClientCache uses to assume an AuthModeAssumeRole tenant's role.
func NewTester(stsSource STSSource, presignTTL time.Duration) Tester {
	return &tester{sts: stsSource, presignTTL: presignTTL}
}

func (t *tester) Test(ctx context.Context, tenantID string, b ResolvedBucket) TestResult {
	res := TestResult{Public: PublicCheck{Status: PublicNotChecked}}
	store, err := newStore(ctx, t.sts, storeOptions{presignTTL: t.presignTTL}, b)
	if err != nil {
		res.EndpointErr = err
		return res
	}
	defer closeIdle(store)
	_, res.CanPresign = storage.PresignerOf(store)
	if checker, ok := store.(storage.BucketChecker); ok {
		if err := checker.BucketExists(ctx); err != nil {
			res.EndpointErr = err
			return res
		}
	}
	if b.AuthMode == AuthModeGCPServiceAccount {
		if err := CheckClaim(ctx, store, tenantID); err != nil {
			res.EndpointErr = err
			return res
		}
	}
	owner, found, err := ReadMarker(ctx, store)
	switch {
	case err != nil:
		res.EndpointErr = err
		return res
	case found && owner != tenantID:
		res.EndpointErr = ErrMarkerMismatch
		return res
	case !found:
		if err := WriteMarker(ctx, store, tenantID); err != nil {
			res.EndpointErr = err
			return res
		}
	}
	res.Public = signProbe(ctx, store)
	return res
}

func (t *tester) VerifyClaim(ctx context.Context, tenantID string, b ResolvedBucket) error {
	store, err := newStore(ctx, t.sts, storeOptions{presignTTL: t.presignTTL}, b)
	if err != nil {
		return err
	}
	defer closeIdle(store)
	return CheckClaim(ctx, store, tenantID)
}

func (t *tester) VerifyMarker(ctx context.Context, tenantID string, b ResolvedBucket) error {
	store, err := newStore(ctx, t.sts, storeOptions{presignTTL: t.presignTTL}, b)
	if err != nil {
		return err
	}
	defer closeIdle(store)
	owner, found, err := ReadMarker(ctx, store)
	switch {
	case err != nil:
		return err
	case !found:
		return ErrMarkerMissing
	case owner != tenantID:
		return ErrMarkerMismatch
	}
	return nil
}

// signProbe presigns a GET of the ownership marker for the public endpoint.
// It makes no request to it.
func signProbe(ctx context.Context, store storage.Store) PublicCheck {
	presigner, ok := storage.PresignerOf(store)
	if !ok {
		return PublicCheck{Status: PublicCannotPresign}
	}
	p, err := presigner.PresignGet(ctx, MarkerKey, storage.PresignOptions{TTL: ProbeTTL, ResponseContentType: "text/plain"})
	if err != nil {
		return PublicCheck{Status: PublicError, Detail: "presign failed"}
	}
	return PublicCheck{Status: PublicSigned, Host: p.Host, ProbeURL: p.URL, ProbeExpiresAt: p.ExpiresAt}
}
