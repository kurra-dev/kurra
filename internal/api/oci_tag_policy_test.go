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

// A tag pulled again, whose upstream only confirms with a HEAD that it still
// names the manifest held, is judged from the verdict kept for that manifest:
// a signed one is served and an unsigned one refused, without its signature
// being looked up again, and the tag is recorded as on the first pull. Each
// tag is pulled alone, as a manifest pulled after its signed index inherits
// the index's verification.
func TestOCIMirror_ATagConfirmedByAHeadIsJudgedFromItsKeptVerdict(t *testing.T) {
	for _, tc := range []struct {
		tag  string
		want int
	}{{"latest", http.StatusOK}, {"unsigned", http.StatusUnavailableForLegalReasons}} {
		env := newRequiringMirrorEnv(t)
		images := &fakeOCIImageStore{}
		env.deps.OCIImages = images
		path := "/v2/distroless/static/manifests/" + tc.tag
		if rec := env.get(path); rec.Code != tc.want {
			t.Fatalf("%s: first pull = %d, want %d", tc.tag, rec.Code, tc.want)
		}
		env.up.sent()
		looked := env.up.sigCount()
		if rec := env.get(path); rec.Code != tc.want {
			t.Fatalf("%s: pulled again = %d, want %d (%s)", tc.tag, rec.Code, tc.want, rec.Body)
		}
		if sent := env.up.sent(); len(sent) != 1 || sent[0] != "HEAD manifests/"+tc.tag {
			t.Fatalf("%s: pulled again, the upstream was sent %v; want one HEAD of the tag", tc.tag, sent)
		}
		if env.up.sigCount() != looked {
			t.Fatalf("%s: the signature was looked up again", tc.tag)
		}
		if tc.want == http.StatusOK && len(images.tagCalls) != 2 {
			t.Fatalf("%s: tag records %+v, want one per pull", tc.tag, images.tagCalls)
		}
	}
}

// Without a policy nothing is judged, and a tag is served as before.
func TestOCIMirror_ATagIsServedWithoutAPolicy(t *testing.T) {
	env := newCosignMirrorEnv(t)
	if rec := env.get("/v2/distroless/static/manifests/unsigned"); rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", rec.Code)
	}
}
