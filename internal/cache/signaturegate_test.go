package cache

import (
	"context"
	"crypto/sha1" //nolint:gosec // npm integrity values may be sha1
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// signatureAdapter is a fakeAdapter whose registry signs its metadata.
type signatureAdapter struct {
	*fakeAdapter
	signed       registry.SignedVersion
	keys         []registry.SigningKey
	keysErr      error
	keysExpected bool
	covered      bool

	signedReads int
	keyFetches  int
}

func newSignatureAdapter(body string) *signatureAdapter {
	return &signatureAdapter{fakeAdapter: &fakeAdapter{name: "npm", body: body}, covered: true, keysExpected: true}
}

func (a *signatureAdapter) SignatureMetadata(art registry.Artifact) (registry.Artifact, bool) {
	meta := art
	meta.Path, meta.Version = "", ""
	return meta, a.covered
}

func (a *signatureAdapter) SignedVersion(registry.Artifact, []byte) (registry.SignedVersion, error) {
	a.signedReads++
	return a.signed, nil
}

func (a *signatureAdapter) SigningKeys(context.Context, registry.Artifact, *registry.Credential) ([]registry.SigningKey, error) {
	a.keyFetches++
	return a.keys, a.keysErr
}

func (a *signatureAdapter) KeysExpected(registry.Artifact) bool { return a.keysExpected }

// FetchMetadata serves the packument signatures are read from.
func (a *signatureAdapter) FetchMetadata(context.Context, registry.Artifact, *registry.Credential, string) (registry.MetadataResult, error) {
	return registry.MetadataResult{StatusCode: 200, Body: []byte(`{}`)}, nil
}

// enforcing is the smallest policy: refuse whatever does not pass.
type enforcing struct {
	err      error
	checked  int
	verified int
}

func (e *enforcing) CheckSignature(ctx context.Context, _ auth.Principal, _ registry.Artifact, l SignatureLookup) (SignatureVerdict, error) {
	e.checked++
	if e.err != nil {
		return SignatureVerdict{}, e.err
	}
	rec, found, err := l.Stored(ctx)
	if err != nil {
		return SignatureVerdict{}, err
	}
	if !found || rec.State == signature.StateUnverifiable {
		e.verified++
		rec = l.Verify(ctx)
	}
	if rec.Passes() {
		return SignatureVerdict{}, nil
	}
	return SignatureVerdict{Blocked: true, Reason: rec.Reason}, nil
}

type sigFixture struct {
	gw        *Gateway
	adapter   *signatureAdapter
	principal auth.Principal
	art       registry.Artifact
	policy    *enforcing
}

// signedFile is a gateway over an adapter whose registry signs the file with
// key (or leaves it unsigned when key is nil).
func signedFile(t *testing.T, sign *testSigner) sigFixture {
	t.Helper()
	return signedFileWithIntegrity(t, sign, sriOf("tarball-bytes"))
}

// sriOf is the sha512 subresource-integrity value of body.
func sriOf(body string) string {
	sum := sha512.Sum512([]byte(body))
	return "sha512-" + base64.StdEncoding.EncodeToString(sum[:])
}

// signedFileWithIntegrity is signedFile with the registry signing integrity,
// which need not name the file's bytes.
func signedFileWithIntegrity(t *testing.T, sign *testSigner, integrity string) sigFixture {
	t.Helper()
	adapter := newSignatureAdapter("tarball-bytes")
	if sign != nil {
		adapter.signed = sign.sign(t, "pkg@1.0.0:"+integrity)
		adapter.signed.Integrity = integrity
		adapter.keys = []registry.SigningKey{sign.key}
	} else {
		adapter.signed = registry.SignedVersion{Message: []byte("pkg@1.0.0:" + integrity), Integrity: integrity}
		adapter.keys = []registry.SigningKey{}
		adapter.keysErr = registry.ErrNoSigningKeys
	}
	gw, principal, art := ageGateway(adapter.fakeAdapter, memstore.New())
	gw.Signatures = signature.New(nil)
	return sigFixture{gw: gw, adapter: adapter, principal: principal, art: art, policy: &enforcing{}}
}

// A registry signature vouches for the file only through the integrity it
// signs: one whose integrity names other bytes is recorded invalid, and a
// policy that requires a signature refuses the file. A sha1 integrity binds
// the same way.
func TestGatewayFetch_TheSignedIntegrityMustNameTheStoredBytes(t *testing.T) {
	sha1Of := func(body string) string {
		sum := sha1.Sum([]byte(body)) //nolint:gosec // npm integrity values may be sha1
		return "sha1-" + base64.StdEncoding.EncodeToString(sum[:])
	}
	for name, tc := range map[string]struct {
		integrity string
		want      signature.State
	}{
		"sha512 naming the bytes":   {sriOf("tarball-bytes"), signature.StateVerified},
		"sha1 naming the bytes":     {sha1Of("tarball-bytes"), signature.StateVerified},
		"sha512 naming other bytes": {sriOf("other-bytes"), signature.StateInvalid},
		"sha1 naming other bytes":   {sha1Of("other-bytes"), signature.StateInvalid},
		"no integrity":              {"", signature.StateInvalid},
	} {
		t.Run(name, func(t *testing.T) {
			f := signedFileWithIntegrity(t, newTestSigner(t, "k1"), tc.integrity)
			_ = f.fetch(t)
			rec, ok := f.stored(t)
			if !ok || rec.State != tc.want {
				t.Fatalf("record = %+v, %v; want %s", rec, ok, tc.want)
			}
		})
	}

	f := signedFileWithIntegrity(t, newTestSigner(t, "k1"), sriOf("other-bytes"))
	f.gw.Signature = f.policy
	if err := f.fetch(t); err == nil {
		t.Fatal("a file whose signed integrity names other bytes was served under a policy requiring a signature")
	}
}

func (f sigFixture) fetch(t *testing.T) error {
	t.Helper()
	rc, _, err := f.gw.FetchWithAdapter(context.Background(), f.principal, f.art, f.adapter)
	if err == nil {
		_, _ = io.Copy(io.Discard, rc)
		_ = rc.Close()
	}
	return err
}

func (f sigFixture) stored(t *testing.T) (signature.Record, bool) {
	t.Helper()
	rec, ok, err := f.gw.Signatures.Stored(context.Background(), f.principal.TenantID, storageKey(f.principal, f.art))
	if err != nil {
		t.Fatal(err)
	}
	return rec, ok
}

// Every build verifies on the miss and keeps the result, and none of them
// refuses a pull for it.
func TestGatewayFetch_MissRecordsTheSignatureAndNeverRefuses(t *testing.T) {
	signer := newTestSigner(t, "k1")
	f := signedFile(t, signer)
	if err := f.fetch(t); err != nil {
		t.Fatalf("a verified pull failed: %v", err)
	}
	rec, ok := f.stored(t)
	if !ok || rec.State != signature.StateVerified || rec.KeyID != "k1" {
		t.Fatalf("record = %+v, %v, want verified by k1", rec, ok)
	}

	// A signature that does not verify is recorded, and the file is still
	// served: acting on it is the enterprise policy.
	bad := signedFile(t, signer)
	bad.adapter.signed.Message = []byte("pkg@1.0.0:sha512-TAMPERED")
	if err := bad.fetch(t); err != nil {
		t.Fatalf("recording must not refuse a pull: %v", err)
	}
	if rec, _ := bad.stored(t); rec.State != signature.StateInvalid {
		t.Fatalf("state = %q, want invalid", rec.State)
	}
}

func TestGatewayFetch_PolicyRefusalLeavesNothingStored(t *testing.T) {
	signer := newTestSigner(t, "k1")
	f := signedFile(t, signer)
	f.adapter.signed.Message = []byte("pkg@1.0.0:sha512-TAMPERED")
	f.gw.Signature = f.policy

	err := f.fetch(t)
	var blocked *ErrSignatureBlocked
	if !errors.As(err, &blocked) {
		t.Fatalf("want ErrSignatureBlocked, got %v", err)
	}
	if blocked.Verdict.Reason == "" {
		t.Fatal("verdict reason must reach the caller")
	}
	store, _ := f.gw.storageFor(context.Background(), f.principal.TenantID)
	if exists, _ := store.Exists(context.Background(), storageKey(f.principal, f.art)); exists {
		t.Fatal("refused artifact left in storage")
	}
}

// A refusal reaches the block index under the signature gate, so the blocked
// packages page can list it.
func TestGatewayFetch_PolicyRefusalIsIndexedUnderTheSignatureGate(t *testing.T) {
	f := signedFile(t, newTestSigner(t, "k1"))
	f.adapter.signed.Message = []byte("pkg@1.0.0:sha512-TAMPERED")
	f.gw.Signature = f.policy
	refusals := &recordedRefusals{}
	f.gw.Refusals = refusals

	if err := f.fetch(t); err == nil {
		t.Fatal("expected a refusal")
	}
	if len(refusals.events) != 1 {
		t.Fatalf("indexed %d refusals, want 1", len(refusals.events))
	}
	e := refusals.events[0]
	if e.Gate != policy.GateSignature || e.Decision != policy.Block || e.TenantID != f.principal.TenantID || e.Name != f.art.Name {
		t.Fatalf("event = %+v", e)
	}
	if len(e.Reasons) != 1 || e.Reasons[0] == "" {
		t.Fatalf("reasons = %v, want the verdict's reason", e.Reasons)
	}
}

// The property the record exists for: a cached pull is judged from what was
// kept, and the upstream is not contacted at all.
func TestGatewayFetch_CachedPullNeedsNoUpstream(t *testing.T) {
	signer := newTestSigner(t, "k1")
	f := signedFile(t, signer)
	if err := f.fetch(t); err != nil {
		t.Fatal(err)
	}
	f.gw.Signature = f.policy

	// The upstream goes away: no signatures to read, no keys to fetch.
	f.adapter.signedReads, f.adapter.keyFetches = 0, 0
	f.adapter.keysErr = context.DeadlineExceeded

	for range 3 {
		if err := f.fetch(t); err != nil {
			t.Fatalf("a cached, verified file was refused with the upstream down: %v", err)
		}
	}
	if f.policy.checked != 3 || f.policy.verified != 0 {
		t.Fatalf("checked %d, re-verified %d; want every pull checked and none re-verified", f.policy.checked, f.policy.verified)
	}
	if f.adapter.signedReads != 0 || f.adapter.keyFetches != 0 {
		t.Fatalf("upstream read %d signatures and %d keys on cached pulls, want 0", f.adapter.signedReads, f.adapter.keyFetches)
	}
}

// A policy tightened after caching refuses a cached file whose record fails.
func TestGatewayFetch_PolicyTightenedAfterCachingBlocksTheCachedCopy(t *testing.T) {
	signer := newTestSigner(t, "k1")
	f := signedFile(t, signer)
	f.adapter.signed.Message = []byte("pkg@1.0.0:sha512-TAMPERED")
	if err := f.fetch(t); err != nil {
		t.Fatalf("recording only: %v", err)
	}

	f.gw.Signature = f.policy
	var blocked *ErrSignatureBlocked
	if err := f.fetch(t); !errors.As(err, &blocked) {
		t.Fatalf("want the cached copy refused, got %v", err)
	}
}

// A file with no kept record is verified once, then served from its record.
func TestGatewayFetch_FileWithNoRecordIsVerifiedOnceThenKept(t *testing.T) {
	signer := newTestSigner(t, "k1")
	f := signedFile(t, signer)
	if err := f.fetch(t); err != nil {
		t.Fatal(err)
	}
	// Forget the record, as for a file cached before records were kept.
	f.gw.Signatures = signature.New(nil)
	f.gw.Signature = f.policy

	for range 3 {
		if err := f.fetch(t); err != nil {
			t.Fatal(err)
		}
	}
	if f.policy.verified != 1 {
		t.Fatalf("verified %d times, want 1: the first pull verifies, the rest read the record", f.policy.verified)
	}
}

func TestGatewayFetch_SignatureCheckerErrorFailsSecure(t *testing.T) {
	f := signedFile(t, newTestSigner(t, "k1"))
	f.gw.Signature = &enforcing{err: errors.New("settings unavailable")}

	var blocked *ErrSignatureBlocked
	if err := f.fetch(t); !errors.As(err, &blocked) {
		t.Fatalf("want ErrSignatureBlocked, got %v", err)
	}
}

// Without the recorder there is nothing to enforce from.
func TestGatewayFetch_NoRecorderMeansNoSignatureWork(t *testing.T) {
	f := signedFile(t, newTestSigner(t, "k1"))
	f.gw.Signatures = nil
	f.gw.Signature = f.policy
	if err := f.fetch(t); err != nil {
		t.Fatal(err)
	}
	if f.policy.checked != 0 || f.adapter.keyFetches != 0 {
		t.Fatalf("checked %d, fetched keys %d; want no signature work", f.policy.checked, f.adapter.keyFetches)
	}
}

// An adapter that does not sign its metadata is never offered to anything.
func TestGatewayFetch_AdapterWithoutSignaturesIsNotCovered(t *testing.T) {
	plain := &fakeAdapter{name: "npm", body: "body"}
	gw, principal, art := ageGateway(plain, memstore.New())
	gw.Signatures = signature.New(nil)
	policy := &enforcing{}
	gw.Signature = policy

	rc, _, err := gw.FetchWithAdapter(context.Background(), principal, art, plain)
	if err != nil {
		t.Fatal(err)
	}
	_ = rc.Close()
	if policy.checked != 0 {
		t.Fatalf("policy consulted %d times for an adapter with no signatures", policy.checked)
	}

	notThisFile := newSignatureAdapter("body")
	notThisFile.covered = false
	if err := gw.checkSignature(context.Background(), principal, art, "k", notThisFile, nil); err != nil || policy.checked != 0 {
		t.Fatalf("a file with no signature metadata must pass untouched: err=%v checked=%d", err, policy.checked)
	}
}

// Direct mode stores nothing, so the policy verifies live and keeps nothing.
func TestGatewayCheckSignature_WithNoStorageKeyVerifiesLive(t *testing.T) {
	signer := newTestSigner(t, "k1")
	f := signedFile(t, signer)
	f.gw.Signature = f.policy

	if err := f.gw.checkSignature(context.Background(), f.principal, f.art, "", f.adapter, nil); err != nil {
		t.Fatal(err)
	}
	if f.policy.verified != 1 {
		t.Fatalf("verified %d times, want 1", f.policy.verified)
	}
	if _, ok := f.stored(t); ok {
		t.Fatal("a file that is not cached must not get a record")
	}
}

func TestGatewaySignatureSource_KeysExpectedFollowsTheAdapter(t *testing.T) {
	f := signedFile(t, newTestSigner(t, "k1"))
	src := newSignatureSource(f.gw, f.principal, f.art, f.adapter)
	if !src.KeysExpected() {
		t.Fatal("the public registry publishes keys")
	}
	f.adapter.keysExpected = false
	if src.KeysExpected() {
		t.Fatal("a private registry may publish none")
	}
	if _, ok := src.ReleasedAt(context.Background()); ok {
		t.Fatal("an adapter with no release times states none")
	}
	_ = time.Now
}
