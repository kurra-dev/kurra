package cache

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/settings"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/sigstoreverify"
)

const (
	// defaultSpoolMaxFileBytes bounds one spooled file unless
	// WithSpoolMaxFileBytes sets otherwise; a file larger than this is stored
	// but not checked on its bytes.
	defaultSpoolMaxFileBytes = 1 << 30
	// contentVerifyTimeout bounds one check, which may ask a remote log.
	contentVerifyTimeout = 90 * time.Second
	// spoolBufferBytes batches the small writes a stream arrives in into
	// fewer writes to the temp file.
	spoolBufferBytes = 256 << 10
)

// contentVerifierFor returns the adapter's content check for art, if it has
// one that applies.
func contentVerifierFor(adapter registry.Adapter, art registry.Artifact) (registry.ContentVerifier, bool) {
	cv, ok := adapter.(registry.ContentVerifier)
	if !ok || !cv.VerifiesContent(art) {
		return nil, false
	}
	return cv, true
}

// verifiable reports whether anything can judge art: signed metadata, or the
// file's own bytes.
func verifiable(adapter registry.Adapter, art registry.Artifact) bool {
	if _, _, ok := signedBy(adapter, art); ok {
		return true
	}
	_, ok := contentVerifierFor(adapter, art)
	return ok
}

// schemeFor names what the adapter compares art with, or "" when nothing
// judges it.
func schemeFor(adapter registry.Adapter, art registry.Artifact) string {
	if _, _, ok := signedBy(adapter, art); ok {
		return registry.SchemeSignature
	}
	if cv, ok := contentVerifierFor(adapter, art); ok {
		return cv.VerificationScheme()
	}
	return ""
}

// contentSpool copies a stream to a temp file as it passes, so a
// ContentVerifier can read the whole file once it is stored. Writing to it
// never fails the stream it copies: a spool that could not be filled just
// leaves the file unchecked. A nil *contentSpool is a valid empty one.
type contentSpool struct {
	f      *os.File
	w      *bufio.Writer
	n      int64
	max    int64
	failed bool
	// budget is the bytes shared by every spool; held is what this one has
	// taken from it. A nil budget is no limit.
	budget *spoolBudget
	held   int64
}

// newContentSpool opens a temp file in dir ("" for the system's), or returns
// nil when it cannot. Its bytes are counted against budget, and it stops being
// a faithful copy past maxBytes.
func newContentSpool(dir string, budget *spoolBudget, maxBytes int64) *contentSpool {
	f, err := os.CreateTemp(dir, "kurra-verify-*")
	if err != nil {
		slog.Warn("verify: cannot spool a file to check it", "err", err)
		return nil
	}
	return &contentSpool{f: f, w: bufio.NewWriterSize(f, spoolBufferBytes), max: maxBytes, budget: budget}
}

// newSpool is newContentSpool in the gateway's spool directory, under its
// budget and per-file cap.
func (g *Gateway) newSpool() *contentSpool {
	return newContentSpool(g.spoolDir, g.spoolBudget, g.spoolMaxFile)
}

// fail marks the spool as no longer a faithful copy, and gives back its disk
// and its share of the budget at once rather than when it is closed.
func (s *contentSpool) fail() {
	s.failed = true
	_ = s.f.Truncate(0)
	s.budget.release(s.held)
	s.held = 0
}

// judgesBytes reports whether a check of art reads its file from disk: a
// describer, an image or chart manifest an SBOM may be asked for (the trigger
// is skipped for one that holds no image), or with records kept, a content
// verifier or a build attestation.
func (g *Gateway) judgesBytes(adapter registry.Adapter, art registry.Artifact) bool {
	if _, describes := describerFor(adapter, art); describes {
		return true
	}
	if g.Jobs != nil && isOCIManifest(art) {
		return true
	}
	if g.Signatures == nil {
		return false
	}
	_, judged := contentVerifierFor(adapter, art)
	return judged || attestable(adapter, art)
}

// spooledFile is a file's bytes on local disk, for the checks that read them.
// ready flushes it and returns its path, or false when it is not a faithful
// copy of the file.
type spooledFile interface {
	ready() (string, bool)
}

// readyPath is s.ready, false for no file at all.
func readyPath(s spooledFile) (string, bool) {
	if s == nil {
		return "", false
	}
	return s.ready()
}

// VerifyPopulated judges art, whose bytes were just stored by PopulateFromBytes,
// and keeps the records with the cached file: the registry signature, and the
// build attestation where the adapter has one beside it. PopulateFromBytes is
// for a body already relayed to the client, which cannot be refused any more,
// so this only records. It does nothing for an adapter that has nothing to
// judge art by.
func (g *Gateway) VerifyPopulated(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, body []byte) {
	if g.Signatures == nil {
		return
	}
	cv, ok := contentVerifierFor(adapter, art)
	if !ok {
		return
	}
	spool := g.newSpool()
	if spool == nil {
		return
	}
	defer spool.Close()
	_, _ = spool.Write(body)
	key := storageKey(principal, art)
	g.saveSignature(ctx, principal, key, g.judgeContent(ctx, principal, cv, art, adapter, spool))
	if att, judged := g.verifyAttestation(ctx, principal, art, adapter, spool); judged {
		g.saveAttestation(ctx, principal, key, att)
	}
}

// KeepJudged writes the verdicts CheckPoliciesForBytes judged for art before
// its bytes were stored to the stored file's record, now that PopulateFromBytes
// has stored them. Judged first, they had no record to land on and were kept
// only in this process's memory, so the file showed no verdict and another
// replica judged it again. Nothing is verified again; a verdict this process no
// longer holds is left to the next pull.
func (g *Gateway) KeepJudged(ctx context.Context, principal auth.Principal, art registry.Artifact) {
	if g.Signatures == nil {
		return
	}
	key := storageKey(principal, art)
	if rec, ok, err := g.Signatures.Stored(ctx, principal.TenantID, key); err == nil && ok {
		g.saveSignature(ctx, principal, key, rec)
	}
	if rec, ok, err := g.Signatures.StoredAttestation(ctx, principal.TenantID, key); err == nil && ok {
		g.saveAttestation(ctx, principal, key, rec)
	}
}

// CheckPoliciesForBytes runs the registry signature and build attestation
// policies on art, whose bytes are body and are not stored: the manifest a tag
// resolved to, read from the upstream and about to be relayed. A pull by that
// digest is judged by these before it is served, and a client that pulls by tag
// never asks for the manifest by digest, so a pull by tag has to be judged too.
// The verdict is kept with the digest's record, as VerifyPopulated does, so the
// next pull by either name is judged from it. recorded is false when no policy
// is configured: nothing was judged, so the caller has nothing to wait for and
// records in its own time.
func (g *Gateway) CheckPoliciesForBytes(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, body []byte) (recorded bool, err error) {
	if g.Signature == nil && g.Attestation == nil {
		return false, nil
	}
	g.VerifyPopulated(ctx, principal, art, adapter, body)
	return true, g.checkPolicyGates(ctx, principal, art, storageKey(principal, art), adapter)
}

// CheckPoliciesForResolved is CheckPoliciesForBytes for the manifest a tag was
// just confirmed to still name (MetadataResponse.Confirmed), body being this
// tenant's copy of it: a verdict kept for the digest is judged as it stands,
// so its signatures are not looked up again, and body is judged only when none
// is kept. recorded is also true when a verdict is kept with no policy
// configured: there is nothing to record again.
func (g *Gateway) CheckPoliciesForResolved(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, body []byte) (recorded bool, err error) {
	if g.Signatures == nil {
		return g.CheckPoliciesForBytes(ctx, principal, art, adapter, body)
	}
	key := storageKey(principal, art)
	rec, found, err := g.Signatures.StoredFor(ctx, signatureScope(principal, art), key)
	if err != nil || !found || staleAttestationRecord(rec, schemeFor(adapter, art)) {
		return g.CheckPoliciesForBytes(ctx, principal, art, adapter, body)
	}
	if g.Signature == nil && g.Attestation == nil {
		return true, nil
	}
	return true, g.checkPolicyGates(ctx, principal, art, key, adapter)
}

// attestable reports whether adapter can verify a build attestation for art.
func attestable(adapter registry.Adapter, art registry.Artifact) bool {
	av, ok := adapter.(registry.AttestationVerifier)
	return ok && av.HasAttestations(art)
}

// withOrgTrustRoot returns ctx carrying the trust root the tenant's
// organization configured (provenance_trust_root), for the Sigstore verifiers
// of the mirrors to accept alongside Sigstore's public instance. A tenant with
// none, or settings that cannot be read, gets ctx unchanged: the public instance
// alone, which trusts no more than before.
func (g *Gateway) withOrgTrustRoot(ctx context.Context, principal auth.Principal) context.Context {
	if g.Settings == nil {
		return ctx
	}
	eff, err := g.Settings.EffectiveSettings(ctx, principal.TenantID)
	if err != nil {
		return ctx
	}
	raw, ok := eff[settings.KeyProvenanceTrustRoot]
	if !ok {
		return ctx
	}
	doc, err := json.Marshal(raw)
	if err != nil {
		return ctx
	}
	return sigstoreverify.WithExtraTrustedRoot(ctx, doc)
}

// verifyAttestation judges art's build attestation from the spooled file, for
// the second record kept with it. It never refuses: ok is false when there is
// nothing to judge.
func (g *Gateway) verifyAttestation(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, spool spooledFile) (signature.Record, bool) {
	if g.Signatures == nil || !attestable(adapter, art) {
		return signature.Record{}, false
	}
	ctx = g.withQuota(g.withOrgTrustRoot(ctx, principal), principal, art, adapter)
	av := adapter.(registry.AttestationVerifier)
	path, ready := readyPath(spool)
	if !ready {
		return g.Signatures.Judge(registry.Verification{
			State:  registry.VerificationUnverifiable,
			Scheme: registry.SchemeAttestation,
			Reason: "the file could not be read back to check it",
		}), true
	}
	ctx, cancel := context.WithTimeout(ctx, contentVerifyTimeout)
	defer cancel()
	v := av.VerifyAttestation(ctx, art, registry.ContentFile{Path: path})
	if v.Scheme == "" {
		v.Scheme = registry.SchemeAttestation
	}
	if v.State == registry.VerificationNotApplicable {
		return signature.Record{}, false
	}
	return g.Signatures.Judge(v), true
}

// saveAttestation keeps rec with the cached file, best-effort.
func (g *Gateway) saveAttestation(ctx context.Context, principal auth.Principal, key string, rec signature.Record) {
	if g.Signatures == nil {
		return
	}
	if err := g.Signatures.SaveAttestation(ctx, principal.TenantID, key, rec); err != nil {
		recordBestEffortError(ctx, err)
	}
}

func (s *contentSpool) Write(p []byte) (int, error) {
	if s == nil || s.failed {
		return len(p), nil
	}
	if s.n+int64(len(p)) > s.max || !s.budget.reserve(int64(len(p))) {
		s.fail()
		return len(p), nil
	}
	s.held += int64(len(p))
	n, err := s.w.Write(p)
	s.n += int64(n)
	if err != nil {
		s.fail()
	}
	return len(p), nil
}

// ready flushes the spool and returns its path, or false when it is not a
// faithful copy of the stream. The file is only read back by this process
// (or one it starts), through the page cache, so it is not synced to disk.
func (s *contentSpool) ready() (string, bool) {
	if s == nil || s.failed {
		return "", false
	}
	if err := s.w.Flush(); err != nil {
		s.fail()
		return "", false
	}
	return s.f.Name(), true
}

// Close removes the temp file.
func (s *contentSpool) Close() {
	if s == nil {
		return
	}
	_ = s.f.Close()
	_ = os.Remove(s.f.Name())
	s.budget.release(s.held)
	s.held = 0
}

// judgeContent has cv judge the spooled file and returns the record to keep.
func (g *Gateway) judgeContent(ctx context.Context, principal auth.Principal, cv registry.ContentVerifier, art registry.Artifact, adapter registry.Adapter, spool spooledFile) signature.Record {
	rec, _ := g.judgeContentVerdict(ctx, principal, cv, art, adapter, spool)
	return rec
}

// judgeContentVerdict is judgeContent, and the verification the record was made
// from, for a caller that refuses a definitive one.
func (g *Gateway) judgeContentVerdict(ctx context.Context, principal auth.Principal, cv registry.ContentVerifier, art registry.Artifact, adapter registry.Adapter, spool spooledFile) (signature.Record, registry.Verification) {
	path, ok := readyPath(spool)
	if !ok {
		v := registry.Verification{
			State:  registry.VerificationUnverifiable,
			Scheme: cv.VerificationScheme(),
			Reason: "the file could not be read back to check it",
		}
		return g.Signatures.Judge(v), v
	}
	ctx, cancel := context.WithTimeout(g.withOrgTrustRoot(ctx, principal), contentVerifyTimeout)
	defer cancel()
	// The verifier's metered requests (a signature manifest's GET) take their
	// units of the upstream's quota as any other.
	ctx = g.withQuota(ctx, principal, art, adapter)
	// The verifier's requests hold their in-flight slots until it returns.
	call := UpstreamCall{Principal: principal, Artifact: art, Adapter: adapter, Kind: UpstreamMetadata, Throttled: true}
	var slotsMu sync.Mutex
	var slots []func()
	release := func() {
		slotsMu.Lock()
		defer slotsMu.Unlock()
		for _, release := range slots {
			release()
		}
		slots = nil
	}
	defer release()
	v := cv.VerifyContent(ctx, art, registry.ContentFile{
		Path: path,
		Credential: func(ctx context.Context) (*registry.Credential, error) {
			// The verifier makes its own request next, so it is asked to
			// stay within the same protections as any other upstream read.
			call := call
			slotsMu.Lock()
			call.holdsSlot = len(slots) > 0
			slotsMu.Unlock()
			_, cred, release, err := g.beforeUpstream(ctx, call)
			if err == nil {
				slotsMu.Lock()
				slots = append(slots, release)
				slotsMu.Unlock()
			}
			return cred, err
		},
	})
	// Only a verdict the verifier reached says the upstream answered; one it
	// could not reach says nothing it can tell apart from its own failures.
	slotsMu.Lock()
	sent := len(slots) > 0
	slotsMu.Unlock()
	release()
	if sent && v.State != registry.VerificationUnverifiable {
		g.observeHost(ctx, call, nil)
	}
	if v.Scheme == "" {
		v.Scheme = cv.VerificationScheme()
	}
	return g.Signatures.Judge(v), v
}

// verifyStoredContent judges a file already cached, by reading it back. It is
// for a cached file that has no usable record. A file that is not being cached
// (key empty) has no bytes to read, so it cannot be judged.
func (g *Gateway) verifyStoredContent(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, key string, cv registry.ContentVerifier) signature.Record {
	return g.judgeStored(ctx, principal, key, cv.VerificationScheme(), func(spool *contentSpool) signature.Record {
		return g.judgeContent(ctx, principal, cv, art, adapter, spool)
	})
}

// judgeStored reads the cached file at key back into a temp file and has judge
// rule on it. A file that cannot be read back is unverifiable under scheme.
func (g *Gateway) judgeStored(ctx context.Context, principal auth.Principal, key, scheme string, judge func(*contentSpool) signature.Record) signature.Record {
	unverifiable := func(reason string) signature.Record {
		return g.Signatures.Judge(registry.Verification{State: registry.VerificationUnverifiable, Scheme: scheme, Reason: reason})
	}
	if key == "" {
		return unverifiable("a file that is not cached cannot be checked")
	}
	store, err := g.storageFor(ctx, principal.TenantID)
	if err != nil {
		return unverifiable("the cached file could not be read to check it")
	}
	rc, err := store.Get(ctx, key)
	if err != nil {
		return unverifiable("the cached file could not be read to check it")
	}
	defer func() { _ = rc.Close() }()

	spool := g.newSpool()
	if spool == nil {
		return unverifiable("the cached file could not be read to check it")
	}
	defer spool.Close()
	if _, err := io.Copy(spool, rc); err != nil {
		return unverifiable("the cached file could not be read to check it")
	}
	return judge(spool)
}

// describerFor returns the adapter's reader of facts from art's file, if it
// has one that applies.
func describerFor(adapter registry.Adapter, art registry.Artifact) (registry.ContentDescriber, bool) {
	cd, ok := adapter.(registry.ContentDescriber)
	if !ok || !cd.DescribesContent(art) {
		return nil, false
	}
	return cd, true
}

// described is art with the facts its own spooled file states, for its
// catalog row. A file that cannot be read back is recorded without them, and
// marked so a check that needs them knows they are missing.
func described(ctx context.Context, adapter registry.Adapter, art registry.Artifact, spool spooledFile) registry.Artifact {
	cd, ok := describerFor(adapter, art)
	if !ok {
		return art
	}
	path, ready := readyPath(spool)
	if !ready {
		art.FactsUnreadable = true
		return art
	}
	facts, ok := cd.DescribeContent(ctx, art, registry.ContentFile{Path: path})
	if !ok {
		art.FactsUnreadable = true
		return art
	}
	art.CatalogVersion, art.CatalogSource, art.CatalogLicense = facts.Version, facts.SourceName, facts.License
	return art
}
