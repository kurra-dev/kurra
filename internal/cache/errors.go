package cache

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// ErrCredentialUnavailable is returned when the upstream credential a
// mirror references cannot be resolved (missing, deleted, store, decrypt or
// KMS error). The fetch fails closed: no upstream request is made, never an
// anonymous fallback.
var ErrCredentialUnavailable = errors.New("cache: upstream credential unavailable")

// ErrFillStopped is returned to the requests waiting on a coalesced fill that
// the fill stop context ended (see WithFillStopContext), as at shutdown. It
// says nothing about the upstream: the request can be retried on another
// replica. It matches context.Canceled too.
var ErrFillStopped error = fillStopped{}

type fillStopped struct{}

func (fillStopped) Error() string { return "cache: fill stopped by the gateway" }

func (fillStopped) Unwrap() error { return context.Canceled }

// TransferTerminator names a stop of kurra's own as what ended the transfer.
func (fillStopped) TransferTerminator() string { return "shutdown" }

// ErrArtifactBlocked is returned when Gateway.Blocklist rejects an
// artifact, either on a miss or a hit — nil by default (the gate is
// disabled, so this never fires out of the box; see the architecture doc).
// A populate-path block (miss) is not left in storage; a hit-path
// block (hit) leaves the existing blob alone — see BlocklistChecker's doc.
type ErrArtifactBlocked struct {
	Artifact registry.Artifact
	Verdict  policy.Verdict
}

func (e *ErrArtifactBlocked) Error() string {
	reason := strings.Join(e.Verdict.Reasons, "; ")
	if reason == "" {
		reason = e.Verdict.Decision.String()
	}
	return fmt.Sprintf("cache: artifact %s blocked by policy: %s", e.Artifact.CacheKey(), reason)
}

// ErrIntegrity is returned (wrapped in *ErrIntegrityMismatch) when fetched
// bytes don't hash to registry.Artifact.ExpectedSHA256. Nothing is left in
// storage; internal/api answers 502.
var ErrIntegrity = errors.New("cache: upstream bytes failed integrity check")

// ErrIntegrityMismatch carries the computed digest and the one expected.
type ErrIntegrityMismatch struct {
	Artifact registry.Artifact
	// Algorithm is "sha256", or "sha512" when Artifact.ExpectedSHA512 was
	// the check that failed.
	Algorithm string
	Got       string
}

func (e *ErrIntegrityMismatch) Error() string {
	expected := e.Artifact.ExpectedSHA256
	if e.Algorithm == "sha512" {
		expected = e.Artifact.ExpectedSHA512
	}
	return fmt.Sprintf("cache: artifact %s: %s %s does not match expected %s", e.Artifact.CacheKey(), e.Algorithm, e.Got, expected)
}

func (e *ErrIntegrityMismatch) Is(target error) bool { return target == ErrIntegrity }

// ErrContentMismatch is an ErrIntegrity for a file that an authority other than
// the upstream's own metadata shows is not what it should be (the Go checksum
// database, for a module): its verdict was definitive, so the file is refused
// whatever the tenant's policy says. Nothing is left in storage.
type ErrContentMismatch struct {
	Artifact registry.Artifact
	Scheme   string
	Reason   string
}

func (e *ErrContentMismatch) Error() string {
	return fmt.Sprintf("cache: artifact %s: %s", e.Artifact.CacheKey(), e.Reason)
}

func (e *ErrContentMismatch) Is(target error) bool { return target == ErrIntegrity }

// checkSHA256 compares got (raw hash) with art.ExpectedSHA256; "" always passes.
func checkSHA256(art registry.Artifact, got []byte) error {
	if art.ExpectedSHA256 == "" {
		return nil
	}
	gotHex := hex.EncodeToString(got)
	if !strings.EqualFold(gotHex, art.ExpectedSHA256) {
		return &ErrIntegrityMismatch{Artifact: art, Algorithm: "sha256", Got: gotHex}
	}
	return nil
}

// checkSHA512 compares got (raw hash) with art.ExpectedSHA512; "" always passes.
func checkSHA512(art registry.Artifact, got []byte) error {
	if art.ExpectedSHA512 == "" {
		return nil
	}
	gotHex := hex.EncodeToString(got)
	if !strings.EqualFold(gotHex, art.ExpectedSHA512) {
		return &ErrIntegrityMismatch{Artifact: art, Algorithm: "sha512", Got: gotHex}
	}
	return nil
}

// ErrReputationBlocked is returned when Gateway.Reputation flags art as
// Malicious before it's ever fetched from or served out of storage — see
// the typosquatting design. Deliberately a distinct type from ErrArtifactBlocked:
// internal/api maps this to 403 Forbidden with a security-specific
// message, not the generic 451 governance-block response ErrArtifactBlocked
// gets, since typo-squat/name-abuse detection is "this request looks like
// an attack," not "this content is blocked by policy."
type ErrReputationBlocked struct {
	Artifact registry.Artifact
	Verdict  policy.Verdict
}

func (e *ErrReputationBlocked) Error() string {
	reason := strings.Join(e.Verdict.Reasons, "; ")
	if reason == "" {
		reason = e.Verdict.Decision.String()
	}
	return fmt.Sprintf("cache: artifact %s blocked: potential typosquat/name-abuse risk: %s", e.Artifact.CacheKey(), reason)
}

// ErrUpstreamQuotaExhausted is returned when Gateway.Quota counts no pulls
// left for this tenant+upstream — checked before ever calling upstream, so a
// tenant already told "0 remaining, resets in 20 minutes" doesn't spend
// another real request rediscovering that, and again as each metered request
// is sent. Never returned when Gateway.Quota is nil (the default).
//
// Share is set when some of the quota is left but owed to other tenants
// drawing on the same anonymous egress: the tenant has used its fair share,
// and Quota.ResetAt is when enough of its use has aged out of the window to
// bring it below the share.
type ErrUpstreamQuotaExhausted struct {
	Artifact registry.Artifact
	Quota    UpstreamQuotaSnapshot
	Share    bool
}

func (e *ErrUpstreamQuotaExhausted) Error() string {
	if e.Share {
		return fmt.Sprintf("cache: this tenant's share of the upstream quota is used for %s: retry at %s", e.Artifact.CacheKey(), e.Quota.ResetAt.Format(time.RFC3339))
	}
	return fmt.Sprintf("cache: upstream quota exhausted for %s: resets at %s", e.Artifact.CacheKey(), e.Quota.ResetAt.Format(time.RFC3339))
}
