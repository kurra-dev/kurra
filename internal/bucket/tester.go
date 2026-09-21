package bucket

import (
	"context"
	"time"

	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"

	"github.com/kurra-dev/kurra/internal/storage"
)

// testProbeKey is the key Tester.Test checks for, once BucketExists (see
// storage.BucketChecker's doc) has already confirmed the bucket itself is
// reachable — fixed and almost certainly absent, since a real "does this
// connection work" check only needs the client to reach the bucket at
// all, not for any particular object to exist there. Exists returning
// ok=false (not found) with no error is exactly as good a result as
// ok=true at that point: either way, the round trip (AssumeRole for
// AuthModeAssumeRole, then a real S3 call either way) succeeded.
const testProbeKey = ".kurra-connection-test"

// Tester verifies a tenant's bucket config actually works — the backing
// piece for the admin console's "Test connection" action. Deliberately
// separate from ClientCache: that cache is keyed and reused by tenantID,
// which is exactly wrong for a connectivity probe — a probe must never
// perturb (or be served stale from) the persistent client a real request
// path is relying on. Every Test call builds and discards its own client.
type Tester interface {
	// Test attempts a real round trip against b: for AuthModeAssumeRole,
	// assumes b.RoleARN (using kurra's own shared AWS identity and b's
	// own ExternalID) first; either mode then confirms the bucket itself
	// exists (HeadBucket, not just a key-probe — see storage.BucketChecker's
	// doc on why a key-probe alone can't tell "bucket missing" apart from
	// "key missing") before making one cheap key-probe S3 call. A non-nil
	// error means the round trip failed somewhere — for AuthModeAssumeRole,
	// a wrong role ARN, a trust policy that doesn't reference kurra's
	// identity or ExternalID, or a bucket policy that doesn't grant the
	// assumed role access; for AuthModeStatic, a wrong endpoint/access key,
	// a bucket name that doesn't actually exist, or a bucket policy that
	// doesn't grant that key access. The error text (from the AWS SDK)
	// says which.
	Test(ctx context.Context, b ResolvedBucket) error
}

type tester struct {
	sts        stscreds.AssumeRoleAPIClient
	presignTTL time.Duration
}

// NewTester returns a Tester using stsClient — the same shared AWS
// identity ClientCache.Get uses to assume an AuthModeAssumeRole tenant's
// role.
func NewTester(stsClient stscreds.AssumeRoleAPIClient, presignTTL time.Duration) Tester {
	return &tester{sts: stsClient, presignTTL: presignTTL}
}

func (t *tester) Test(ctx context.Context, b ResolvedBucket) error {
	store, err := newStore(ctx, t.sts, t.presignTTL, b)
	if err != nil {
		return err
	}
	if checker, ok := store.(storage.BucketChecker); ok {
		if err := checker.BucketExists(ctx); err != nil {
			return err
		}
	}
	_, err = store.Exists(ctx, testProbeKey)
	return err
}
