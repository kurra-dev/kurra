package cache

import (
	"bytes"
	"context"
	"crypto/sha1" //nolint:gosec // npm integrity values may be sha1 // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-sha1
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signature"
)

// SignatureVerdict is a SignatureChecker's decision about one artifact.
type SignatureVerdict struct {
	// Blocked refuses the artifact.
	Blocked bool
	// Warn lets the artifact through but records Reason: the policy is
	// advisory, or the upstream cannot be verified.
	Warn bool
	// Reason is shown to the operator, and to the client when Blocked.
	Reason string
}

// SignatureLookup is what a SignatureChecker reads about one artifact.
type SignatureLookup interface {
	// Stored returns the record kept when the file was cached. It contacts
	// no upstream, so a cached pull needs nothing from the upstream to be
	// judged. ok is false when none was kept.
	Stored(ctx context.Context) (rec signature.Record, ok bool, err error)
	// Verify judges the signature now, spending upstream reads, and keeps
	// the result for the cached file. For a file with no usable record.
	Verify(ctx context.Context) signature.Record
}

// SignatureChecker enforces the registry signature policy — an
// enterprise-only capability. It decides from the record every build keeps
// (Gateway.Signatures), so enforcing adds no upstream dependency to a cached
// pull. Like Age it is nil by default (no policy) and runs wherever a file
// is served, hit included: the policy can be tightened after a file was
// cached.
type SignatureChecker interface {
	CheckSignature(ctx context.Context, principal auth.Principal, art registry.Artifact, lookup SignatureLookup) (SignatureVerdict, error)
}

// ErrSignatureBlocked is returned when Gateway.Signature refuses an
// artifact whose registry signature is missing or does not verify.
type ErrSignatureBlocked struct {
	Artifact registry.Artifact
	Verdict  SignatureVerdict
}

func (e *ErrSignatureBlocked) Error() string {
	reason := e.Verdict.Reason
	if reason == "" {
		reason = "registry signature not verified"
	}
	return fmt.Sprintf("cache: artifact %s blocked: %s", e.Artifact.CacheKey(), reason)
}

// signedBy returns the adapter's signature support for art, and the metadata
// document that carries its signatures.
func signedBy(adapter registry.Adapter, art registry.Artifact) (registry.SignatureAdapter, registry.Artifact, bool) {
	sa, ok := adapter.(registry.SignatureAdapter)
	if !ok {
		return nil, registry.Artifact{}, false
	}
	meta, ok := sa.SignatureMetadata(art)
	return sa, meta, ok
}

// verifySignature judges art against what its upstream publishes, for the
// record kept with the file: signed metadata where the adapter has it, else
// the file's own bytes (spool, the copy made as it was fetched). It records
// rather than refuses, so the tenant's policy judges the record, except for a
// verdict the verifier calls definitive (the Go checksum database naming
// another hash), which is refused as an ErrContentMismatch. ok is false when
// nothing applies (no recorder, or an adapter with nothing to check against).
//
// digests are the stored file's, when known: a signature over metadata
// vouches for the file only when the integrity it signs names those bytes,
// so a verified signature whose integrity names other bytes is recorded
// invalid. nil (judging before the bytes are read) skips the binding.
func (g *Gateway) verifySignature(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, spool *contentSpool, digests *fileDigests) (signature.Record, bool, error) {
	if g.Signatures == nil {
		return signature.Record{}, false, nil
	}
	var rec signature.Record
	var refusal error
	if _, _, covered := signedBy(adapter, art); covered {
		src := newSignatureSource(g, principal, art, adapter)
		rec = g.Signatures.Verify(ctx, signatureScope(principal, art), src)
		if rec.State == signature.StateVerified && digests != nil && !digests.namedBy(src.signed.Integrity) {
			rec = signature.Record{State: signature.StateInvalid, Scheme: rec.Scheme, KeyID: rec.KeyID, VerifiedAt: rec.VerifiedAt,
				Reason: "the signed integrity does not name the stored file"}
		}
	} else if cv, ok := contentVerifierFor(adapter, art); ok {
		var v registry.Verification
		rec, v = g.judgeContentVerdict(ctx, principal, cv, art, adapter, spool)
		if v.Definitive && v.State == registry.VerificationInvalid {
			refusal = &ErrContentMismatch{Artifact: art, Scheme: v.Scheme, Reason: v.Reason}
		}
	} else {
		return signature.Record{}, false, nil
	}
	if !rec.Passes() {
		slog.WarnContext(ctx, "upstream verification failed", "ecosystem", art.Ecosystem, "name", art.Name, "version", art.Version, "scheme", rec.Scheme, "state", rec.State, "reason", rec.Reason)
	}
	return rec, true, refusal
}

// fileDigests are a stored file's digests.
type fileDigests struct{ sha1, sha256, sha512 []byte }

// digestsOf is the digests of r's bytes.
func digestsOf(r io.Reader) (*fileDigests, error) {
	h1, h256, h512 := sha1.New(), sha256.New(), sha512.New() //nolint:gosec // npm integrity may be sha1 // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-sha1
	if _, err := io.Copy(io.MultiWriter(h1, h256, h512), r); err != nil {
		return nil, err
	}
	return &fileDigests{sha1: h1.Sum(nil), sha256: h256.Sum(nil), sha512: h512.Sum(nil)}, nil
}

// namedBy reports whether sri, one or more space-separated
// "<algorithm>-<base64>" values, names these digests.
func (d *fileDigests) namedBy(sri string) bool {
	for _, v := range strings.Fields(sri) {
		algo, b64, ok := strings.Cut(v, "-")
		if !ok {
			continue
		}
		b64, _, _ = strings.Cut(b64, "?")
		got, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			continue
		}
		var want []byte
		switch algo {
		case "sha512":
			want = d.sha512
		case "sha256":
			want = d.sha256
		case "sha1":
			want = d.sha1
		}
		if want != nil && bytes.Equal(got, want) {
			return true
		}
	}
	return false
}

// storedDigests is the digests of the object at key in the tenant's storage.
func (g *Gateway) storedDigests(ctx context.Context, principal auth.Principal, key string) (*fileDigests, error) {
	store, err := g.TenantStorage(ctx, principal.TenantID)
	if err != nil {
		return nil, err
	}
	rc, err := store.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	return digestsOf(rc)
}

// saveSignature keeps rec with the cached file, best-effort: a record that
// cannot be kept is verified again the next time it is needed.
func (g *Gateway) saveSignature(ctx context.Context, principal auth.Principal, key string, rec signature.Record) {
	if g.Signatures == nil {
		return
	}
	if err := g.Signatures.Save(ctx, principal.TenantID, key, rec); err != nil {
		recordBestEffortError(ctx, err)
	}
}

func signatureScope(principal auth.Principal, art registry.Artifact) signature.Scope {
	return signature.Scope{TenantID: principal.TenantID, RegistryID: art.RegistryID}
}

// checkSignature runs art through Gateway.Signature, if configured.
// key is the file's storage key, empty when it is not being cached; fresh is
// the record just made for it, if any. Fail-secure, like checkAge: a checker
// that cannot decide blocks.
func (g *Gateway) checkSignature(ctx context.Context, principal auth.Principal, art registry.Artifact, key string, adapter registry.Adapter, fresh *signature.Record) error {
	if g.Signature == nil || g.Signatures == nil {
		return nil
	}
	if !verifiable(adapter, art) {
		return nil
	}
	// An attestation is governed by the attestation policy (checkAttestation).
	if schemeFor(adapter, art) == registry.SchemeAttestation {
		return nil
	}
	ctx, span := g.tracer.Start(ctx, "cache.check_signature", trace.WithAttributes(attribute.String("ecosystem", art.Ecosystem)))
	defer span.End()

	lookup := &signatureLookup{g: g, principal: principal, art: art, key: key, adapter: adapter, fresh: fresh}
	verdict, err := g.Signature.CheckSignature(ctx, principal, art, lookup)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "signature check failed")
		verdict = SignatureVerdict{Blocked: true, Reason: "registry signature check failed"}
	}
	span.SetAttributes(attribute.Bool("signature.blocked", verdict.Blocked), attribute.Bool("signature.warn", verdict.Warn))
	if verdict.Warn {
		slog.WarnContext(ctx, "registry signature not verified", "ecosystem", art.Ecosystem, "name", art.Name, "path", art.Path, "reason", verdict.Reason)
	}
	if verdict.Blocked {
		span.SetStatus(codes.Error, "blocked")
		g.recordRefusal(ctx, principal, art, policy.Verdict{Decision: policy.Block, Reasons: []string{verdict.Reason}}, policy.GateSignature)
		return &ErrSignatureBlocked{Artifact: art, Verdict: verdict}
	}
	return nil
}

// SignatureStatus is how the registry signature policy treats one cached
// file, worked out from the kept record alone: no upstream is contacted.
type SignatureStatus struct {
	// Scheme is what the file is compared with (a registry.Scheme constant),
	// known even when nothing was kept for the file yet.
	Scheme string
	// Record is what was kept; meaningful only when Recorded.
	Record   signature.Record
	Recorded bool
	// Enforced is true when a policy checker ruled on the file. Verdict is
	// its decision; Pending is true when the checker would verify the file
	// on its next pull, because no usable record is kept, so no verdict yet.
	Enforced bool
	Pending  bool
	Verdict  SignatureVerdict
}

// SignatureStatus reports how the registry signature policy treats the cached
// file at key. covered is false when the adapter does not sign its metadata,
// so there is nothing to report.
func (g *Gateway) SignatureStatus(ctx context.Context, principal auth.Principal, art registry.Artifact, key string, adapter registry.Adapter) (st SignatureStatus, covered bool, err error) {
	if g.Signatures == nil {
		return SignatureStatus{}, false, nil
	}
	if !verifiable(adapter, art) {
		return SignatureStatus{}, false, nil
	}
	rec, found, err := g.Signatures.StoredFor(ctx, signatureScope(principal, art), key)
	if err != nil {
		return SignatureStatus{}, true, err
	}
	if found && staleAttestationRecord(rec, schemeFor(adapter, art)) {
		rec, found = signature.Record{}, false
	}
	st = SignatureStatus{Scheme: schemeFor(adapter, art), Record: rec, Recorded: found}
	if found && rec.Scheme != "" {
		st.Scheme = rec.Scheme
	}
	if st.Scheme == registry.SchemeAttestation {
		st, err = g.attestationVerdict(ctx, principal, art, st)
		return st, true, err
	}
	if g.Signature == nil {
		return st, true, nil
	}
	look := &storedOnlyLookup{rec: rec, found: found}
	verdict, err := g.Signature.CheckSignature(ctx, principal, art, look)
	if err != nil {
		return st, true, err
	}
	st.Enforced = true
	st.Pending = look.wouldVerify
	if !st.Pending {
		st.Verdict = verdict
	}
	return st, true, nil
}

// storedOnlyLookup answers a SignatureLookup from a record already in hand and
// never verifies: when the checker asks to, it is noted and the answer left
// unjudged.
type storedOnlyLookup struct {
	rec         signature.Record
	found       bool
	wouldVerify bool
}

func (l *storedOnlyLookup) Stored(context.Context) (signature.Record, bool, error) {
	return l.rec, l.found, nil
}

func (l *storedOnlyLookup) Verify(context.Context) signature.Record {
	l.wouldVerify = true
	return signature.Record{State: signature.StateVerified}
}

// signatureLookup is the SignatureLookup for one request.
type signatureLookup struct {
	g         *Gateway
	principal auth.Principal
	art       registry.Artifact
	key       string
	adapter   registry.Adapter
	fresh     *signature.Record
}

func (l *signatureLookup) Stored(ctx context.Context) (signature.Record, bool, error) {
	if l.fresh != nil {
		return *l.fresh, true, nil
	}
	if l.key == "" {
		return signature.Record{}, false, nil
	}
	rec, found, err := l.g.Signatures.StoredFor(ctx, signatureScope(l.principal, l.art), l.key)
	if found && staleAttestationRecord(rec, schemeFor(l.adapter, l.art)) {
		return signature.Record{}, false, err
	}
	return rec, found, err
}

// staleAttestationRecord reports whether rec, kept in the slot of a file's
// registry signature, is a build attestation instead: the record an OCI
// manifest kept there before its registry signature became that record and its
// keyless cosign signature a second one. It says nothing about the registry
// signature, and the policy checker reads a record's state without its scheme,
// so it must not stand in for it: a manifest cached then, signed keylessly,
// would otherwise pass a policy that requires a registry signature.
func staleAttestationRecord(rec signature.Record, scheme string) bool {
	return rec.Scheme == registry.SchemeAttestation && scheme != registry.SchemeAttestation
}

func (l *signatureLookup) Verify(ctx context.Context) signature.Record {
	var rec signature.Record
	if cv, ok := contentVerifierFor(l.adapter, l.art); ok {
		// Judged on the file's own bytes, read back from storage.
		rec = l.g.verifyStoredContent(ctx, l.principal, l.art, l.adapter, l.key, cv)
	} else {
		// Bound to the stored bytes when there are some to read.
		var digests *fileDigests
		if l.key != "" {
			d, err := l.g.storedDigests(ctx, l.principal, l.key)
			if err != nil {
				rec = signature.Record{State: signature.StateUnverifiable, Reason: "the cached file could not be read to check its signature", VerifiedAt: time.Now()}
				l.fresh = &rec
				return rec
			}
			digests = d
		}
		rec, _, _ = l.g.verifySignature(ctx, l.principal, l.art, l.adapter, nil, digests)
	}
	if l.key != "" {
		l.g.saveSignature(ctx, l.principal, l.key, rec)
	}
	l.fresh = &rec
	return rec
}

// adapterSignatureSource is the signature.Source for one request.
type adapterSignatureSource struct {
	g         *Gateway
	principal auth.Principal
	art       registry.Artifact
	adapter   registry.Adapter
	// signed is the last signed version Signed returned.
	signed registry.SignedVersion
}

func newSignatureSource(g *Gateway, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) *adapterSignatureSource {
	return &adapterSignatureSource{g: g, principal: principal, art: art, adapter: adapter}
}

func (s *adapterSignatureSource) Signed(ctx context.Context) (registry.SignedVersion, error) {
	sa, meta, ok := signedBy(s.adapter, s.art)
	if !ok {
		return registry.SignedVersion{}, fmt.Errorf("cache: adapter %s has no signatures", s.adapter.Name())
	}
	body, err := s.g.metadataBody(ctx, s.principal, meta, s.adapter)
	if err != nil {
		return registry.SignedVersion{}, fmt.Errorf("cache: look up signatures: %w", err)
	}
	signed, err := sa.SignedVersion(s.art, body)
	if err == nil {
		s.signed = signed
	}
	return signed, err
}

// Keys spends the same upstream budget a metadata fetch does: the
// per-upstream backoff window, the rate limit and the tenant's credential.
func (s *adapterSignatureSource) Keys(ctx context.Context) ([]registry.SigningKey, error) {
	sa, _, ok := signedBy(s.adapter, s.art)
	if !ok {
		return nil, fmt.Errorf("cache: adapter %s has no signing keys", s.adapter.Name())
	}
	call := UpstreamCall{Principal: s.principal, Artifact: s.art, Adapter: s.adapter, Kind: UpstreamMetadata, Throttled: true}
	return CallUpstream(ctx, s.g, call, func(ctx context.Context, cred *registry.Credential) ([]registry.SigningKey, error) {
		return sa.SigningKeys(ctx, s.art, cred)
	})
}

func (s *adapterSignatureSource) KeysExpected() bool {
	sa, _, ok := signedBy(s.adapter, s.art)
	return ok && sa.KeysExpected(s.art)
}

func (s *adapterSignatureSource) ReleasedAt(ctx context.Context) (time.Time, bool) {
	return s.g.ReleasedAt(ctx, s.principal, s.art, s.adapter)
}

var _ signature.Source = (*adapterSignatureSource)(nil)
