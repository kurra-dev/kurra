package bucket

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

func TestCheckClaim(t *testing.T) {
	ctx := context.Background()
	store := memstore.New()
	if err := CheckClaim(ctx, store, "t1"); !errors.Is(err, ErrClaimMissing) {
		t.Fatalf("no claim = %v, want ErrClaimMissing", err)
	}
	if _, err := store.Put(ctx, ClaimKey, strings.NewReader("t2\n")); err != nil {
		t.Fatal(err)
	}
	if err := CheckClaim(ctx, store, "t1"); !errors.Is(err, ErrClaimMismatch) {
		t.Fatalf("another tenant's claim = %v, want ErrClaimMismatch", err)
	}
	if err := CheckClaim(ctx, store, "t2"); err != nil {
		t.Fatalf("own claim = %v", err)
	}
}

func TestTester_GCPChecksTheClaimBeforeWritingTheMarker(t *testing.T) {
	gcp := ResolvedBucket{Bucket: Bucket{Name: "b", AuthMode: AuthModeGCPServiceAccount, ServiceAccount: "sa@p.iam.gserviceaccount.com"}}

	store := memstore.New()
	useStore(t, store)
	res := newTestTester().Test(t.Context(), "t1", gcp)
	if !errors.Is(res.EndpointErr, ErrClaimMissing) {
		t.Fatalf("Test without a claim = %v, want ErrClaimMissing", res.EndpointErr)
	}
	if _, found, _ := ReadMarker(t.Context(), store); found {
		t.Fatal("a bucket with no claim got an ownership marker")
	}

	if _, err := store.Put(t.Context(), ClaimKey, strings.NewReader("t1")); err != nil {
		t.Fatal(err)
	}
	if err := newTestTester().VerifyClaim(t.Context(), "t1", gcp); err != nil {
		t.Fatalf("VerifyClaim = %v", err)
	}
	if res := newTestTester().Test(t.Context(), "t1", gcp); res.EndpointErr != nil {
		t.Fatalf("Test with the claim = %v", res.EndpointErr)
	}
	if owner, found, _ := ReadMarker(t.Context(), store); !found || owner != "t1" {
		t.Fatalf("marker = %q, %v; want t1", owner, found)
	}
}

func TestFingerprint_ServiceAccount(t *testing.T) {
	a := ResolvedBucket{Bucket: Bucket{Name: "b", AuthMode: AuthModeGCPServiceAccount, ServiceAccount: "a@p.iam.gserviceaccount.com"}}
	b := a
	b.ServiceAccount = "b@p.iam.gserviceaccount.com"
	if fingerprint(a) == fingerprint(b) {
		t.Fatal("a changed service account kept the cached client")
	}
}
