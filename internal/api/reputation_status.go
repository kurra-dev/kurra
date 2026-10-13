// reputation_status.go implements artifactDetail.Reputation. Factored
// into its own file the same way terraform_attestation.go factors
// Attestations out of artifacts.go.
package api

import (
	"context"
	"log/slog"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// reputationStatus is artifactDetail.Reputation's shape. Deliberately not
// governanceStatus reused verbatim: Governance is a persisted,
// admin-authored decision with its own override endpoints (see
// enterprise/artifactgovernance); reputation/typosquat is a live,
// unreviewed heuristic guess with no persisted row and no override path.
//
// Deliberately does not embed notAvailable the way attestationStatus
// does — that would render a spurious empty "reason":"" on the evaluated
// case, since notAvailable's tags have no omitempty.
type reputationStatus struct {
	// Status is "evaluated", "no_data" (the ecosystem has no popular package
	// names to compare the name with, so it was not judged), "not_available"
	// (no checker, or not licensed) or "error".
	Status   string   `json:"status" enums:"evaluated,no_data,not_available,error"`
	Reason   string   `json:"reason,omitempty"`   // set when Status != "evaluated"
	Decision string   `json:"decision,omitempty"` // set when Status == "evaluated": "allow" | "block"
	Reasons  []string `json:"reasons,omitempty"`  // set when Status == "evaluated" and Decision != "allow"; redacted, see redactReputationReasons
	Source   string   `json:"source,omitempty"`   // "automated_detector"; set when Status == "evaluated"
} //@name ReputationStatus

// reputationForDetail is lookupArtifactHandler's Reputation field
// builder. Unlike Governance, absence of a checker/license reports
// not_available explicitly, never a silent allow — three
// independent paths can mean "nothing was really evaluated" (no checker
// wired, org not licensed, ecosystem has no popularity seed data per
// the typosquatting design's "Known gaps") and none of them get to look like a
// real "allow" verdict. A check error degrades this field only, never
// the whole artifactDetail response the way Governance's current error
// handling does.
//
// The org's entitlement is checked explicitly here rather than trusted
// to enterprise/typosquat/gate.go's own internal HasFeature check inside
// Checker.Check — this makes the not_available/evaluated distinction
// correct regardless of what that internal check returns when
// unlicensed, at the cost of one extra cached HasFeature call.
func reputationForDetail(ctx context.Context, deps Deps, principal auth.Principal, ecosystem, name, version, path string) *reputationStatus {
	if deps.Gateway == nil || deps.Gateway.Reputation == nil {
		return &reputationStatus{Status: "not_available", Reason: "no reputation checker configured"}
	}
	if deps.Entitlement != nil {
		licensed, err := deps.Entitlement.HasFeature(ctx, principal.OrganizationID, entitlement.FeatureTyposquatDetection)
		if err != nil {
			slog.WarnContext(ctx, "reputation entitlement check failed", "err", err)
			return &reputationStatus{Status: "error", Reason: "reputation check temporarily unavailable"}
		}
		if !licensed {
			return &reputationStatus{Status: "not_available", Reason: "typosquat detection not licensed for this organization"}
		}
	}

	// A checker with nothing to compare this ecosystem's names with can only
	// answer Allow: report that it did not judge the name, not that it is clean.
	if hasData, known := deps.Gateway.ReputationHasData(ecosystem); known && !hasData {
		return &reputationStatus{Status: "no_data", Reason: "no popular package names for this ecosystem to compare against"}
	}

	art := registry.Artifact{Ecosystem: ecosystem, Name: name, Version: version, Path: path}
	verdict, err := deps.Gateway.CheckReputation(ctx, principal, art)
	if err != nil {
		slog.WarnContext(ctx, "reputation check failed for detail page", "ecosystem", ecosystem, "name", name, "err", err)
		return &reputationStatus{Status: "error", Reason: "reputation check temporarily unavailable"}
	}
	return &reputationStatus{
		Status:   "evaluated",
		Decision: verdict.Decision.String(),
		Reasons:  redactReputationReasons(verdict),
		Source:   "automated_detector",
	}
}

// redactReputationReasons drops enterprise/typosquat's mechanism-
// revealing detail (edit distance, algorithm name, matched candidate
// package) before it reaches the API response. The detail page's reader is the tenant, not the publisher of the
// candidate malicious package, but the endpoint is a scriptable oracle
// over public registry names: the raw reason strings would let anyone
// binary-search the detector's exact thresholds and craft a name that
// evades it, for every tenant, since the popularity index and
// thresholds are shared process-wide config, not tenant-scoped secrets.
// verdict.Reasons is never passed through verbatim.
func redactReputationReasons(verdict policy.Verdict) []string {
	switch verdict.Decision {
	case policy.Block:
		return []string{"name closely resembles a well-known package (automated similarity check)"}
	case policy.Warn:
		return []string{"name resembles a well-known package; served with a warning (automated similarity check)"}
	default:
		return nil
	}
}
