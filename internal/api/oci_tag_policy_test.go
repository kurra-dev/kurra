package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signature"
)

// requireAttestation is the smallest attestation policy that requires one:
// whatever does not verify is refused, and what has no usable record is judged.
type requireAttestation struct{}

func (requireAttestation) CheckAttestation(ctx context.Context, _ auth.Principal, _ registry.Artifact, l cache.AttestationLookup) (cache.SignatureVerdict, error) {
	rec, found, err := l.Stored(ctx)
	if err != nil {
		return cache.SignatureVerdict{}, err
	}
	if !found || rec.State == signature.StateUnverifiable {
		rec = l.Verify(ctx)
	}
	if rec.Passes() {
		return cache.SignatureVerdict{}, nil
	}
	return cache.SignatureVerdict{Blocked: true, Reason: rec.Reason}, nil
}

func newRequiringMirrorEnv(t *testing.T) *cosignMirrorEnv {
	t.Helper()
	env := newCosignMirrorEnv(t)
	env.deps.Gateway.Attestation = requireAttestation{}
	return env
}

// A client that pulls an image by tag never asks for its manifest by digest, so
// the tag is where the build attestation policy has to be applied. A manifest
// that is not signed is refused by tag as it is by digest. Each pull is made
// alone: a manifest fetched after its signed index would inherit the index's
// verification.
func TestOCIMirror_TheAttestationPolicyRefusesAnUnsignedManifestPulledByTag(t *testing.T) {
	byDigest := newRequiringMirrorEnv(t).get("/v2/distroless/static/manifests/" + cosignChildDigest)
	if byDigest.Code != http.StatusUnavailableForLegalReasons {
		t.Fatalf("an unsigned manifest by digest: status %d, want 451", byDigest.Code)
	}
	byTag := newRequiringMirrorEnv(t).get("/v2/distroless/static/manifests/unsigned")
	if byTag.Code != byDigest.Code {
		t.Errorf("the same manifest by tag: status %d, want %d, as by digest (%s)", byTag.Code, byDigest.Code, byTag.Body.String())
	}
}

// A tag whose manifest is signed is served, and the verdict is kept so the
// manifests it lists are judged from it.
func TestOCIMirror_TheAttestationPolicyServesASignedManifestPulledByTag(t *testing.T) {
	env := newRequiringMirrorEnv(t)
	if rec := env.get("/v2/distroless/static/manifests/latest"); rec.Code != http.StatusOK {
		t.Fatalf("a signed index by tag: status %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	if rec := env.get("/v2/distroless/static/manifests/" + cosignChildDigest); rec.Code != http.StatusOK {
		t.Errorf("a manifest of the signed index by digest: status %d, want 200", rec.Code)
	}
}

// Without a policy nothing is judged, and a tag is served as before.
func TestOCIMirror_ATagIsServedWithoutAPolicy(t *testing.T) {
	env := newCosignMirrorEnv(t)
	if rec := env.get("/v2/distroless/static/manifests/unsigned"); rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", rec.Code)
	}
}
