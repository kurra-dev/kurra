package cache

import (
	"context"
	"os"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// attestingAdapter is a fakeAdapter whose upstream also publishes a build
// attestation.
type attestingAdapter struct {
	*fakeAdapter
	has   bool
	state registry.VerificationState
	calls int
	seen  []byte
}

func (a *attestingAdapter) HasAttestations(registry.Artifact) bool { return a.has }

func (a *attestingAdapter) VerifyAttestation(_ context.Context, _ registry.Artifact, content registry.ContentFile) registry.Verification {
	a.calls++
	a.seen, _ = os.ReadFile(content.Path)
	v := registry.Verification{State: a.state, Scheme: registry.SchemeAttestation}
	switch a.state {
	case registry.VerificationVerified:
		v.KeyID = "https://github.com/o/r/.github/workflows/release.yml@refs/tags/v1"
	default:
		v.Reason = "the version's build provenance does not verify for these bytes"
	}
	return v
}

func attestingFixture(t *testing.T, state registry.VerificationState) (*Gateway, *attestingAdapter, auth.Principal, registry.Artifact) {
	t.Helper()
	adapter := &attestingAdapter{fakeAdapter: &fakeAdapter{name: "npm", body: "tarball-bytes"}, has: true, state: state}
	gw, principal, art := ageGateway(adapter.fakeAdapter, memstore.New())
	gw.Signatures = signature.New(nil)
	return gw, adapter, principal, art
}

func fetchWith(t *testing.T, gw *Gateway, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) error {
	t.Helper()
	rc, _, err := gw.FetchWithAdapter(context.Background(), principal, art, adapter)
	if err == nil {
		_ = rc.Close()
	}
	return err
}

func TestFetch_KeepsABuildAttestationRecordForTheFetchedBytes(t *testing.T) {
	gw, adapter, principal, art := attestingFixture(t, registry.VerificationVerified)
	if err := fetchWith(t, gw, principal, art, adapter); err != nil {
		t.Fatal(err)
	}
	if string(adapter.seen) != "tarball-bytes" {
		t.Fatalf("verifier saw %q", adapter.seen)
	}
	rec, ok, err := gw.Signatures.StoredAttestation(context.Background(), principal.TenantID, storageKey(principal, art))
	if err != nil || !ok || rec.State != signature.StateVerified || rec.Scheme != registry.SchemeAttestation || rec.KeyID == "" {
		t.Fatalf("attestation record = %+v, %v, %v", rec, ok, err)
	}
	// It is a second record: the file's registry signature record is separate.
	if _, ok, _ := gw.Signatures.Stored(context.Background(), principal.TenantID, storageKey(principal, art)); ok {
		t.Fatal("the attestation was kept as the registry signature record")
	}
}

// Nothing enforces attestations yet, so a bad one never stops a pull.
func TestFetch_AFailedAttestationDoesNotRefuseThePull(t *testing.T) {
	gw, adapter, principal, art := attestingFixture(t, registry.VerificationInvalid)
	if err := fetchWith(t, gw, principal, art, adapter); err != nil {
		t.Fatalf("pull refused: %v", err)
	}
	rec, ok, _ := gw.Signatures.StoredAttestation(context.Background(), principal.TenantID, storageKey(principal, art))
	if !ok || rec.State != signature.StateInvalid {
		t.Fatalf("attestation record = %+v, %v", rec, ok)
	}
}

func TestFetch_NoAttestationRecordWhenNothingAppliesOrIsNotApplicable(t *testing.T) {
	gw, adapter, principal, art := attestingFixture(t, registry.VerificationVerified)
	adapter.has = false
	if err := fetchWith(t, gw, principal, art, adapter); err != nil {
		t.Fatal(err)
	}
	if adapter.calls != 0 {
		t.Fatalf("an artifact with no attestations was judged %d times", adapter.calls)
	}

	gw, adapter, principal, art = attestingFixture(t, registry.VerificationNotApplicable)
	if err := fetchWith(t, gw, principal, art, adapter); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := gw.Signatures.StoredAttestation(context.Background(), principal.TenantID, storageKey(principal, art)); ok {
		t.Fatal("a record was kept for a registry that publishes no attestations")
	}
}
