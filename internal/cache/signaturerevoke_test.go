package cache

import (
	"context"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/signature"
)

// revokedAt answers the time a registry last had a key revoked.
type revokedAt struct{ last time.Time }

func (r *revokedAt) LastRevoked(context.Context, string, string) (time.Time, error) {
	return r.last, nil
}

// revocationFixture is a file of a registry, verified and cached under a
// policy that requires a signature, with a clock the test moves.
func revocationFixture(t *testing.T) (sigFixture, *revokedAt, *time.Time) {
	t.Helper()
	f := signedFile(t, newTestSigner(t, "k1"))
	f.art.RegistryID = "r1"
	revs := &revokedAt{}
	now := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	f.gw.Signatures.Now = func() time.Time { return now }
	f.gw.Signatures.Revocations = revs

	if err := f.fetch(t); err != nil {
		t.Fatalf("first pull: %v", err)
	}
	f.gw.Signature = f.policy
	if err := f.fetch(t); err != nil {
		t.Fatalf("cached pull under the policy: %v", err)
	}
	if f.policy.verified != 0 {
		t.Fatalf("the cached pull verified %d times, want 0", f.policy.verified)
	}
	return f, revs, &now
}

// stopVouching makes a check made now fail, as one does once the key that
// vouched for the file is revoked.
func stopVouching(f sigFixture) {
	f.adapter.signed.Message = []byte("pkg@1.0.0:sha512-NOT-WHAT-WAS-SIGNED")
}

// A file verified by a key stops passing a policy that requires a signature on
// the next pull after the key is revoked.
func TestGatewayFetch_ARevokedKeyNoLongerVouchesForACachedFile(t *testing.T) {
	f, revs, now := revocationFixture(t)

	revs.last = now.Add(time.Minute)
	*now = now.Add(2 * time.Minute)
	stopVouching(f)

	if err := f.fetch(t); err == nil {
		t.Fatal("a file verified by a key since revoked was served under a policy requiring a signature")
	}
	if f.policy.verified != 1 {
		t.Fatalf("verified %d times after the revoke, want 1", f.policy.verified)
	}
}

// The memo keeps a passing record for ten minutes, and a revoke inside that
// time still reaches it.
func TestGatewayFetch_ARevokeReachesTheRecordKeptInMemory(t *testing.T) {
	f, revs, now := revocationFixture(t)

	*now = now.Add(time.Minute)
	revs.last = *now
	*now = now.Add(time.Minute)
	stopVouching(f)

	if err := f.fetch(t); err == nil {
		t.Fatal("the memo kept a revoked key's verification passing")
	}
}

// Judging the file again is not a block: a file still vouched for by another
// key passes, and keeps its new record.
func TestGatewayFetch_AFileStillVouchedForPassesAgainAfterARevoke(t *testing.T) {
	f, revs, now := revocationFixture(t)

	revs.last = now.Add(time.Minute)
	*now = now.Add(2 * time.Minute)

	for range 3 {
		if err := f.fetch(t); err != nil {
			t.Fatalf("a file a key still vouches for was refused: %v", err)
		}
	}
	if f.policy.verified != 1 {
		t.Fatalf("verified %d times, want 1: once after the revoke, then from the new record", f.policy.verified)
	}
	rec, ok := f.stored(t)
	if !ok || rec.State != signature.StateVerified || !rec.VerifiedAt.Equal(*now) {
		t.Fatalf("record = %+v, %v; want verified at the time of the new check", rec, ok)
	}
}
