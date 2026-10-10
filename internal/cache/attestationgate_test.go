package cache

import (
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// attEnforcing is the smallest attestation policy: refuse whatever does not
// pass, and verify what has no usable record, like the enterprise one.
type attEnforcing struct {
	err      error
	checked  int
	verified int
}

func (e *attEnforcing) CheckAttestation(ctx context.Context, _ auth.Principal, _ registry.Artifact, l AttestationLookup) (SignatureVerdict, error) {
	e.checked++
	if e.err != nil {
		return SignatureVerdict{}, e.err
	}
	rec, found, err := l.Stored(ctx)
	if err != nil {
		return SignatureVerdict{}, err
	}
	if !found || rec.State == signature.StateUnverifiable {
		e.verified++
		rec = l.Verify(ctx)
	}
	if rec.Passes() {
		return SignatureVerdict{}, nil
	}
	return SignatureVerdict{Blocked: true, Reason: rec.Reason}, nil
}

// A second-record adapter: its registry signature is not in play, only the
// attestation the adapter also publishes.
func TestAttestationPolicy_RefusesAFailingAttestationAndLeavesNothingStored(t *testing.T) {
	gw, adapter, principal, art := attestingFixture(t, registry.VerificationInvalid)
	gw.Attestation = &attEnforcing{}
	refusals := &recordedRefusals{}
	gw.Refusals = refusals

	var blocked *ErrAttestationBlocked
	if err := fetchWith(t, gw, principal, art, adapter); !errors.As(err, &blocked) {
		t.Fatalf("want ErrAttestationBlocked, got %v", err)
	}
	store, _ := gw.storageFor(context.Background(), principal.TenantID)
	if exists, _ := store.Exists(context.Background(), storageKey(principal, art)); exists {
		t.Fatal("a refused file was left in storage")
	}
	if len(refusals.events) != 1 || refusals.events[0].Gate != policy.GateAttestation {
		t.Fatalf("refusals = %+v", refusals.events)
	}
}

func TestAttestationPolicy_AVerifiedFileIsServedAndLaterJudgedFromItsRecord(t *testing.T) {
	gw, adapter, principal, art := attestingFixture(t, registry.VerificationVerified)
	if err := fetchWith(t, gw, principal, art, adapter); err != nil {
		t.Fatal(err)
	}
	policyCheck := &attEnforcing{}
	gw.Attestation = policyCheck
	calls := adapter.calls
	for range 3 {
		if err := fetchWith(t, gw, principal, art, adapter); err != nil {
			t.Fatalf("a verified cached file was refused: %v", err)
		}
	}
	if adapter.calls != calls || policyCheck.verified != 0 {
		t.Fatalf("the cached pulls verified again: adapter %d->%d, policy %d", calls, adapter.calls, policyCheck.verified)
	}
}

// The policy can be tightened after a file was cached: the next pull is judged
// from the record kept when it was.
func TestAttestationPolicy_TightenedAfterCachingRefusesTheCachedFile(t *testing.T) {
	gw, adapter, principal, art := attestingFixture(t, registry.VerificationInvalid)
	if err := fetchWith(t, gw, principal, art, adapter); err != nil {
		t.Fatalf("recording must not refuse a pull: %v", err)
	}
	gw.Attestation = &attEnforcing{}
	var blocked *ErrAttestationBlocked
	if err := fetchWith(t, gw, principal, art, adapter); !errors.As(err, &blocked) {
		t.Fatalf("want ErrAttestationBlocked on the cached pull, got %v", err)
	}
}

func TestAttestationPolicy_CheckerErrorFailsSecure(t *testing.T) {
	gw, adapter, principal, art := attestingFixture(t, registry.VerificationVerified)
	gw.Attestation = &attEnforcing{err: errors.New("settings down")}
	var blocked *ErrAttestationBlocked
	if err := fetchWith(t, gw, principal, art, adapter); !errors.As(err, &blocked) {
		t.Fatalf("want ErrAttestationBlocked, got %v", err)
	}
}

// A file cached before attestations were checked is read back once.
func TestAttestationPolicy_FileWithNoRecordIsCheckedFromStorageOnce(t *testing.T) {
	gw, adapter, principal, art := attestingFixture(t, registry.VerificationVerified)
	if err := fetchWith(t, gw, principal, art, adapter); err != nil {
		t.Fatal(err)
	}
	gw.Signatures = signature.New(nil) // forget the records
	policyCheck := &attEnforcing{}
	gw.Attestation = policyCheck
	adapter.calls = 0
	for range 3 {
		if err := fetchWith(t, gw, principal, art, adapter); err != nil {
			t.Fatal(err)
		}
	}
	if policyCheck.verified != 1 || adapter.calls != 1 {
		t.Fatalf("policy verified %d times, adapter ran %d; want 1 and 1", policyCheck.verified, adapter.calls)
	}
	if string(adapter.seen) != "tarball-bytes" {
		t.Fatalf("the attestation was judged on %q", adapter.seen)
	}
}

// primaryAttester is an adapter whose attestation is its only verification, so
// it is the file's one record, as for PyPI.
type primaryAttester struct {
	*fakeAdapter
	state registry.VerificationState
}

func (a *primaryAttester) VerifiesContent(registry.Artifact) bool { return true }
func (a *primaryAttester) VerificationScheme() string             { return registry.SchemeAttestation }
func (a *primaryAttester) VerifyContent(context.Context, registry.Artifact, registry.ContentFile) registry.Verification {
	v := registry.Verification{State: a.state, Scheme: registry.SchemeAttestation, KeyID: "https://github.com/o/r/.github/workflows/release.yml@refs/tags/v1"}
	if a.state != registry.VerificationVerified {
		v.Reason = "the publisher attached no attestation to this file"
	}
	return v
}

// Such a record is governed by the attestation policy, never by the registry
// signature policy, whatever mode each is in.
func TestAttestationPolicy_AnAttestationOnlyAdapterIsJudgedByTheAttestationPolicy(t *testing.T) {
	adapter := &primaryAttester{fakeAdapter: &fakeAdapter{name: "pypi", body: "wheel-bytes"}, state: registry.VerificationUnsigned}
	gw, principal, art := ageGateway(adapter.fakeAdapter, memstore.New())
	art.Ecosystem = "pypi"
	gw.Signatures = signature.New(nil)
	sig := &enforcing{}
	gw.Signature = sig
	att := &attEnforcing{}
	gw.Attestation = att

	var blocked *ErrAttestationBlocked
	if err := fetchWith(t, gw, principal, art, adapter); !errors.As(err, &blocked) {
		t.Fatalf("want ErrAttestationBlocked, got %v", err)
	}
	if sig.checked != 0 {
		t.Fatalf("the registry signature policy ruled on an attestation %d times", sig.checked)
	}

	// With no attestation policy it is recorded, not refused, whatever the
	// signature policy says.
	gw.Attestation = nil
	if err := fetchWith(t, gw, principal, art, adapter); err != nil {
		t.Fatalf("an attestation was refused by the signature policy: %v", err)
	}
	if rec, ok, _ := gw.Signatures.Stored(context.Background(), principal.TenantID, storageKey(principal, art)); !ok || rec.State != signature.StateUnsigned {
		t.Fatalf("record = %+v, %v", rec, ok)
	}
}

func TestAttestationStatus_ReportsThePolicyVerdictFromTheRecordAlone(t *testing.T) {
	gw, adapter, principal, art := attestingFixture(t, registry.VerificationInvalid)
	if err := fetchWith(t, gw, principal, art, adapter); err != nil {
		t.Fatal(err)
	}
	key := storageKey(principal, art)

	st, covered, err := gw.AttestationStatus(context.Background(), principal, art, key, adapter)
	if err != nil || !covered || !st.Recorded || st.Enforced || st.Record.State != signature.StateInvalid {
		t.Fatalf("no policy: %+v covered=%v err=%v", st, covered, err)
	}

	adapter.calls = 0
	gw.Attestation = &attEnforcing{}
	st, _, err = gw.AttestationStatus(context.Background(), principal, art, key, adapter)
	if err != nil || !st.Enforced || !st.Verdict.Blocked || st.Pending {
		t.Fatalf("with policy: %+v err=%v", st, err)
	}
	if adapter.calls != 0 {
		t.Fatal("reading the status contacted the upstream")
	}

	// A file with no record is pending, not judged.
	gw.Signatures = signature.New(nil)
	st, _, _ = gw.AttestationStatus(context.Background(), principal, art, key, adapter)
	if !st.Pending || st.Verdict.Blocked {
		t.Fatalf("no record: %+v", st)
	}

	// An adapter with nothing to attest is not covered.
	if _, covered, _ := gw.AttestationStatus(context.Background(), principal, art, key, &fakeAdapter{name: "npm"}); covered {
		t.Fatal("an adapter that publishes no attestation was covered")
	}
}
