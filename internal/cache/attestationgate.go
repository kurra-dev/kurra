package cache

import (
	"context"
	"fmt"
	"log/slog"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signature"
)

// AttestationLookup is what an AttestationChecker reads about one artifact: the
// record kept for its build attestation, wherever that is kept.
type AttestationLookup interface {
	// Stored returns the record kept when the file was cached. It contacts no
	// upstream, so a cached pull needs nothing from the upstream to be judged.
	// ok is false when none was kept.
	Stored(ctx context.Context) (rec signature.Record, ok bool, err error)
	// Verify judges the attestation now, spending upstream reads, and keeps the
	// result for the cached file. For a file with no usable record.
	Verify(ctx context.Context) signature.Record
}

// AttestationChecker enforces the build attestation policy, an enterprise-only
// capability. It decides from the record every build keeps, so enforcing adds
// no upstream dependency to a cached pull. It is nil by default (no policy).
// It reuses SignatureVerdict: refuse, let through with a warning, or pass.
type AttestationChecker interface {
	CheckAttestation(ctx context.Context, principal auth.Principal, art registry.Artifact, lookup AttestationLookup) (SignatureVerdict, error)
}

// ErrAttestationBlocked is returned when Gateway.Attestation refuses an
// artifact whose build attestation is missing where one is required, does not
// verify, or names a publisher that is not allowed.
type ErrAttestationBlocked struct {
	Artifact registry.Artifact
	Verdict  SignatureVerdict
}

func (e *ErrAttestationBlocked) Error() string {
	reason := e.Verdict.Reason
	if reason == "" {
		reason = "build attestation not verified"
	}
	return fmt.Sprintf("cache: artifact %s blocked: %s", e.Artifact.CacheKey(), reason)
}

// attestationSlot says where art's build attestation record is kept.
type attestationSlot int

const (
	slotNone attestationSlot = iota
	// slotSecondary: the adapter also has a registry signature, so the
	// attestation is a second record (npm).
	slotSecondary
	// slotPrimary: the attestation is the adapter's only verification (PyPI,
	// RubyGems, OCI), so it is the file's one record.
	slotPrimary
)

func attestationSlotOf(adapter registry.Adapter, art registry.Artifact) attestationSlot {
	if attestable(adapter, art) {
		return slotSecondary
	}
	if schemeFor(adapter, art) == registry.SchemeAttestation {
		return slotPrimary
	}
	return slotNone
}

// AttestationIsPrimary reports whether art's build attestation is the adapter's
// only verification (PyPI, RubyGems, OCI), so SignatureStatus already reports
// it and AttestationStatus would repeat that record.
func AttestationIsPrimary(adapter registry.Adapter, art registry.Artifact) bool {
	return attestationSlotOf(adapter, art) == slotPrimary
}

// attestationLookup is the AttestationLookup for one request.
type attestationLookup struct {
	g         *Gateway
	principal auth.Principal
	art       registry.Artifact
	key       string
	adapter   registry.Adapter
	slot      attestationSlot
	fresh     *signature.Record
	primary   *signatureLookup
}

func (l *attestationLookup) Stored(ctx context.Context) (signature.Record, bool, error) {
	if l.fresh != nil {
		return *l.fresh, true, nil
	}
	if l.key == "" {
		return signature.Record{}, false, nil
	}
	if l.slot == slotPrimary {
		return l.primary.Stored(ctx)
	}
	return l.g.Signatures.StoredAttestation(ctx, l.principal.TenantID, l.key)
}

func (l *attestationLookup) Verify(ctx context.Context) signature.Record {
	if l.slot == slotPrimary {
		rec := l.primary.Verify(ctx)
		l.fresh = &rec
		return rec
	}
	rec := l.g.judgeStored(ctx, l.principal, l.key, registry.SchemeAttestation, func(spool *contentSpool) signature.Record {
		rec, ok := l.g.verifyAttestation(ctx, l.principal, l.art, l.adapter, spool)
		if !ok {
			return l.g.Signatures.Judge(registry.Verification{State: registry.VerificationNotApplicable, Scheme: registry.SchemeAttestation})
		}
		return rec
	})
	if l.key != "" {
		l.g.saveAttestation(ctx, l.principal, l.key, rec)
	}
	l.fresh = &rec
	return rec
}

// checkAttestation runs art through Gateway.Attestation, if configured. key is
// the file's storage key, empty when it is not being cached; fresh is the
// record just made for it, if any. Fail-secure: a checker that cannot decide
// blocks.
func (g *Gateway) checkAttestation(ctx context.Context, principal auth.Principal, art registry.Artifact, key string, adapter registry.Adapter, fresh *signature.Record) error {
	if g.Attestation == nil || g.Signatures == nil {
		return nil
	}
	slot := attestationSlotOf(adapter, art)
	if slot == slotNone {
		return nil
	}
	ctx, span := g.tracer.Start(ctx, "cache.check_attestation", trace.WithAttributes(attribute.String("ecosystem", art.Ecosystem)))
	defer span.End()

	lookup := &attestationLookup{g: g, principal: principal, art: art, key: key, adapter: adapter, slot: slot, fresh: fresh}
	if slot == slotPrimary {
		lookup.primary = &signatureLookup{g: g, principal: principal, art: art, key: key, adapter: adapter, fresh: fresh}
	}
	verdict, err := g.Attestation.CheckAttestation(ctx, principal, art, lookup)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "attestation check failed")
		verdict = SignatureVerdict{Blocked: true, Reason: "build attestation check failed"}
	}
	span.SetAttributes(attribute.Bool("attestation.blocked", verdict.Blocked), attribute.Bool("attestation.warn", verdict.Warn))
	if verdict.Warn {
		slog.WarnContext(ctx, "build attestation not verified", "ecosystem", art.Ecosystem, "name", art.Name, "path", art.Path, "reason", verdict.Reason)
	}
	if verdict.Blocked {
		span.SetStatus(codes.Error, "blocked")
		g.recordRefusal(ctx, principal, art, policy.Verdict{Decision: policy.Block, Reasons: []string{verdict.Reason}}, policy.GateAttestation)
		return &ErrAttestationBlocked{Artifact: art, Verdict: verdict}
	}
	return nil
}

// AttestationStatus is SignatureStatus for the build attestation: what was kept
// for the cached file at key and how the attestation policy treats it, worked
// out from the record alone. covered is false when the adapter publishes no
// attestation for art. For an adapter whose attestation is its only
// verification this is the same record SignatureStatus reports.
func (g *Gateway) AttestationStatus(ctx context.Context, principal auth.Principal, art registry.Artifact, key string, adapter registry.Adapter) (st SignatureStatus, covered bool, err error) {
	if g.Signatures == nil {
		return SignatureStatus{}, false, nil
	}
	slot := attestationSlotOf(adapter, art)
	if slot == slotNone {
		return SignatureStatus{}, false, nil
	}
	var (
		rec   signature.Record
		found bool
	)
	if slot == slotPrimary {
		rec, found, err = g.Signatures.Stored(ctx, principal.TenantID, key)
	} else {
		rec, found, err = g.Signatures.StoredAttestation(ctx, principal.TenantID, key)
	}
	if err != nil {
		return SignatureStatus{}, true, err
	}
	st = SignatureStatus{Scheme: registry.SchemeAttestation, Record: rec, Recorded: found}
	st, err = g.attestationVerdict(ctx, principal, art, st)
	return st, true, err
}

// attestationVerdict fills in how the attestation policy treats the record in
// st, without verifying anything.
func (g *Gateway) attestationVerdict(ctx context.Context, principal auth.Principal, art registry.Artifact, st SignatureStatus) (SignatureStatus, error) {
	if g.Attestation == nil {
		return st, nil
	}
	look := &storedOnlyLookup{rec: st.Record, found: st.Recorded}
	verdict, err := g.Attestation.CheckAttestation(ctx, principal, art, look)
	if err != nil {
		return st, err
	}
	st.Enforced = true
	st.Pending = look.wouldVerify
	if !st.Pending {
		st.Verdict = verdict
	}
	return st, nil
}
