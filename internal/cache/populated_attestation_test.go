package cache

import (
	"context"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signature"
)

// recordingAdapter is an adapter with a registry signature of its own (judged
// by VerifyContent) and a build attestation beside it, as an OCI chart has: its
// provenance file and its cosign signature.
type recordingAdapter struct {
	*attestingAdapter
}

func (recordingAdapter) VerifiesContent(registry.Artifact) bool { return true }
func (recordingAdapter) VerificationScheme() string             { return registry.SchemeSignature }
func (recordingAdapter) VerifyContent(context.Context, registry.Artifact, registry.ContentFile) registry.Verification {
	return registry.Verification{State: registry.VerificationVerified, Scheme: registry.SchemeSignature, KeyID: "ABCD"}
}

// A body judged after it was relayed, by the manifest a tag resolved to, keeps
// both records, so the attestation policy has one to read as the signature
// policy has.
func TestVerifyPopulated_KeepsTheAttestationBesideTheSignature(t *testing.T) {
	gw, att, principal, art := attestingFixture(t, registry.VerificationVerified)
	adapter := recordingAdapter{att}

	gw.VerifyPopulated(context.Background(), principal, art, adapter, []byte("manifest-bytes"))

	key := storageKey(principal, art)
	sig, ok, err := gw.Signatures.Stored(context.Background(), principal.TenantID, key)
	if err != nil || !ok || sig.State != signature.StateVerified || sig.Scheme != registry.SchemeSignature {
		t.Fatalf("signature record = %+v, %v, %v", sig, ok, err)
	}
	rec, ok, err := gw.Signatures.StoredAttestation(context.Background(), principal.TenantID, key)
	if err != nil || !ok || rec.State != signature.StateVerified || rec.Scheme != registry.SchemeAttestation {
		t.Fatalf("attestation record = %+v, %v, %v", rec, ok, err)
	}
	if string(att.seen) != "manifest-bytes" {
		t.Fatalf("the attestation was judged on %q", att.seen)
	}
}

// An adapter with no second record keeps none.
func TestVerifyPopulated_KeepsNoAttestationWhereThereIsNone(t *testing.T) {
	gw, att, principal, art := attestingFixture(t, registry.VerificationVerified)
	att.has = false

	gw.VerifyPopulated(context.Background(), principal, art, recordingAdapter{att}, []byte("manifest-bytes"))

	if _, ok, _ := gw.Signatures.StoredAttestation(context.Background(), principal.TenantID, storageKey(principal, art)); ok {
		t.Fatal("an attestation record was kept for an artifact that has none")
	}
	if att.calls != 0 {
		t.Fatalf("the attestation was judged %d times", att.calls)
	}
}
