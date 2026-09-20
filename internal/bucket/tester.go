package bucket

import (
	"context"
	"time"

	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
)

// testProbeKey is the key Tester.Test checks for — fixed and almost
// certainly absent, since a real "does this connection work" check only
// needs the assumed-role client to reach the bucket at all, not for any
// particular object to exist there. Exists returning ok=false (not
// found) with no error is exactly as good a result as ok=true: either
// way, the round trip (AssumeRole, then a real S3 call) succeeded.
const testProbeKey = ".kurra-connection-test"

// Tester verifies a tenant's bucket config actually works — the backing
// piece for the admin console's "Test connection" action. Deliberately
// separate from ClientCache: that cache is keyed and reused by tenantID,
// which is exactly wrong for a connectivity probe — a probe must never
// perturb (or be served stale from) the persistent client a real request
// path is relying on. Every Test call builds and discards its own
// AssumeRole session.
type Tester interface {
	// Test attempts a real round trip against b: assumes b.RoleARN
	// (using kurra's own shared AWS identity and b's own ExternalID),
	// then makes one cheap S3 call. A non-nil error means the round trip
	// failed somewhere — a wrong role ARN, a trust policy that doesn't
	// reference kurra's identity or ExternalID, a bucket in the wrong
	// region, or a bucket policy that doesn't grant the assumed role
	// access — the error text (from the AWS SDK) says which.
	Test(ctx context.Context, b Bucket) error
}

type tester struct {
	sts        stscreds.AssumeRoleAPIClient
	presignTTL time.Duration
}

// NewTester returns a Tester using stsClient — the same shared AWS
// identity ClientCache.Get uses to assume each tenant's role.
func NewTester(stsClient stscreds.AssumeRoleAPIClient, presignTTL time.Duration) Tester {
	return &tester{sts: stsClient, presignTTL: presignTTL}
}

func (t *tester) Test(ctx context.Context, b Bucket) error {
	store := newAssumeRoleStore(t.sts, t.presignTTL, b)
	_, err := store.Exists(ctx, testProbeKey)
	return err
}
