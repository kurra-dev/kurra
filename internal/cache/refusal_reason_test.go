package cache

import (
	"fmt"
	"testing"

	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// A replica that waited on another's fetch tells its client the refusal's
// reason, so the outcome it was handed carries only that, not the artifact key
// or the check's own error text.
func TestOutcomeOf_PolicyRefusalCarriesOnlyTheReason(t *testing.T) {
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.3.0"}
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"blocklist":   {&ErrArtifactBlocked{Artifact: art, Verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged", "also flagged"}}}, "flagged; also flagged"},
		"no reasons":  {&ErrArtifactBlocked{Artifact: art, Verdict: policy.Verdict{Decision: policy.Block}}, policy.Block.String()},
		"age":         {&ErrAgeBlocked{Artifact: art, Verdict: AgeVerdict{Blocked: true, Reason: "released 2 days ago; policy requires 7 days"}}, "released 2 days ago; policy requires 7 days"},
		"signature":   {&ErrSignatureBlocked{Artifact: art, Verdict: SignatureVerdict{Blocked: true, Reason: "signature not verified"}}, "signature not verified"},
		"attestation": {&ErrAttestationBlocked{Artifact: art, Verdict: SignatureVerdict{Blocked: true, Reason: "no attestation"}}, "no attestation"},
		"reputation":  {&ErrReputationBlocked{Artifact: art, Verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"typosquat"}}}, "typosquat"},
		"peer":        {&ErrRefusedByPeer{Artifact: art, Kind: RefusalPolicy, Reason: "from the first replica"}, "from the first replica"},
		"wrapped":     {fmt.Errorf("populate: %w", &ErrAgeBlocked{Artifact: art, Verdict: AgeVerdict{Blocked: true, Reason: "too new"}}), "too new"},
	} {
		t.Run(name, func(t *testing.T) {
			got := outcomeOf(tc.err)
			if got.Status != OutcomeRefused || got.Kind != RefusalPolicy || got.Reason != tc.want {
				t.Fatalf("outcome = %+v, want a policy refusal with reason %q", got, tc.want)
			}
		})
	}
}
