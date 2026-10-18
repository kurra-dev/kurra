package cache

import (
	"context"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signature"
)

// An OCI manifest cached before its registry signature became its primary
// record kept its keyless cosign signature there, as an attestation. The policy
// checker reads a record's state and not its scheme, so that record must not be
// read as the registry signature: a manifest signed keylessly would pass a
// policy that requires a registry signature.
func TestSignatureLookup_AnAttestationInThePrimarySlotIsNotARegistrySignature(t *testing.T) {
	gw, att, principal, art := attestingFixture(t, registry.VerificationVerified)
	adapter := recordingAdapter{att}
	key := storageKey(principal, art)
	ctx := context.Background()
	lookup := &signatureLookup{g: gw, principal: principal, art: art, key: key, adapter: adapter}

	for name, tc := range map[string]struct {
		rec   signature.Record
		found bool
	}{
		"a build attestation, kept before the change": {signature.Record{State: signature.StateVerified, Scheme: registry.SchemeAttestation}, false},
		"a registry signature":                        {signature.Record{State: signature.StateVerified, Scheme: registry.SchemeSignature}, true},
		"a record from before schemes were kept":      {signature.Record{State: signature.StateVerified}, true},
	} {
		if err := gw.Signatures.Save(ctx, principal.TenantID, key, tc.rec); err != nil {
			t.Fatal(err)
		}
		_, found, err := lookup.Stored(ctx)
		if err != nil || found != tc.found {
			t.Errorf("%s: found = %v, %v; want %v", name, found, err, tc.found)
		}
	}
}

// The status shown for a cached file is read from the same record, so it says
// the registry signature has not been recorded, not that it verified.
func TestSignatureStatus_AnAttestationInThePrimarySlotIsNotRecorded(t *testing.T) {
	gw, att, principal, art := attestingFixture(t, registry.VerificationVerified)
	adapter := recordingAdapter{att}
	key := storageKey(principal, art)
	ctx := context.Background()

	if err := gw.Signatures.Save(ctx, principal.TenantID, key, signature.Record{State: signature.StateVerified, Scheme: registry.SchemeAttestation}); err != nil {
		t.Fatal(err)
	}
	st, covered, err := gw.SignatureStatus(ctx, principal, art, key, adapter)
	if err != nil || !covered {
		t.Fatalf("status: covered=%v err=%v", covered, err)
	}
	if st.Recorded || st.Scheme != registry.SchemeSignature {
		t.Fatalf("status = %+v", st)
	}

	if err := gw.Signatures.Save(ctx, principal.TenantID, key, signature.Record{State: signature.StateVerified, Scheme: registry.SchemeSignature}); err != nil {
		t.Fatal(err)
	}
	if st, _, _ := gw.SignatureStatus(ctx, principal, art, key, adapter); !st.Recorded || st.Record.State != signature.StateVerified {
		t.Fatalf("a registry signature record: %+v", st)
	}
}
