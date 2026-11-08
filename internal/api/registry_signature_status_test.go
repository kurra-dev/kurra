package api

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

type sigEntitlement struct {
	entitlement.Checker
	licensed bool
}

func (s sigEntitlement) HasFeature(_ context.Context, _ string, f entitlement.Feature) (bool, error) {
	return s.licensed && f == entitlement.FeatureRegistrySignatures, nil
}

type sigSettings map[string]any

func (s sigSettings) EffectiveSettings(context.Context, string) (map[string]any, error) {
	return s, nil
}

// sigPolicy is a SignatureChecker that blocks what does not pass, and asks to
// verify what has no record, like the enterprise one.
type sigPolicy struct{ err error }

func (p sigPolicy) CheckSignature(ctx context.Context, _ auth.Principal, _ registry.Artifact, l cache.SignatureLookup) (cache.SignatureVerdict, error) {
	if p.err != nil {
		return cache.SignatureVerdict{}, p.err
	}
	rec, found, _ := l.Stored(ctx)
	if !found {
		rec = l.Verify(ctx)
	}
	if rec.Passes() {
		return cache.SignatureVerdict{}, nil
	}
	return cache.SignatureVerdict{Blocked: true, Reason: rec.Reason}, nil
}

const sigKey = "t1/npm/lodash/4.17.21"

// newSignatureEnv is newDetailAgeEnv with the recorder wired and the policy
// licensed, set to "require".
func newSignatureEnv(t *testing.T) *detailAgeEnv {
	t.Helper()
	env := newDetailAgeEnv(t)
	env.rec.StorageKey = sigKey
	env.deps.Gateway.Signatures = signature.New(nil)
	env.deps.Gateway.Signature = sigPolicy{}
	env.deps.Gateway.Settings = sigSettings{tenancy.SignaturePolicyKey: "require"}
	env.deps.Entitlement = sigEntitlement{licensed: true}
	return env
}

func (e *detailAgeEnv) signature(withPolicy bool) *registrySignatureStatus {
	return registrySignatureForDetail(context.Background(), e.deps, auth.Principal{TenantID: "t1", OrganizationID: "o1"}, "t1", e.rec, withPolicy)
}

func (e *detailAgeEnv) record(t *testing.T, rec signature.Record) {
	t.Helper()
	if err := e.deps.Gateway.Signatures.Save(context.Background(), "t1", sigKey, rec); err != nil {
		t.Fatal(err)
	}
}

func TestRegistrySignatureForDetail_RecordedStateIsForEveryCaller(t *testing.T) {
	env := newSignatureEnv(t)
	at := time.Date(2026, 10, 10, 9, 0, 0, 0, time.UTC)
	env.record(t, signature.Record{State: signature.StateVerified, KeyID: "SHA256:abc", VerifiedAt: at})

	got := env.signature(false)
	if got == nil || got.State != "verified" || got.KeyID != "SHA256:abc" || got.VerifiedAt == nil || !got.VerifiedAt.Equal(at) {
		t.Fatalf("status = %+v", got)
	}
	if got.Policy != "" || got.Blocked {
		t.Fatalf("a caller without governance read must not see the policy: %+v", got)
	}
}

func TestRegistrySignatureForDetail_PolicyFieldsNeedPermissionAndLicence(t *testing.T) {
	env := newSignatureEnv(t)
	env.record(t, signature.Record{State: signature.StateInvalid, Reason: "does not verify", VerifiedAt: time.Now()})

	got := env.signature(true)
	if got == nil || got.State != "invalid" || got.Policy != "require" || !got.Blocked || got.Reason == "" {
		t.Fatalf("status = %+v, want invalid, require, blocked", got)
	}

	env.deps.Entitlement = sigEntitlement{licensed: false}
	got = env.signature(true)
	if got == nil || got.State != "invalid" {
		t.Fatalf("an unlicensed org still sees what was found: %+v", got)
	}
	if got.Policy != "" || got.Blocked {
		t.Fatalf("an unlicensed org has no policy: %+v", got)
	}

	// OSS: the recorder runs, no checker is wired.
	env = newSignatureEnv(t)
	env.deps.Gateway.Signature = nil
	env.record(t, signature.Record{State: signature.StateUnsigned, Reason: "no signature"})
	if got := env.signature(true); got == nil || got.State != "unsigned" || got.Policy != "" || got.Blocked {
		t.Fatalf("status = %+v, want the state and no policy", got)
	}
}

func TestRegistrySignatureForDetail_NoRecordYet(t *testing.T) {
	env := newSignatureEnv(t)
	got := env.signature(true)
	if got == nil || got.State != "not_recorded" {
		t.Fatalf("status = %+v, want not_recorded", got)
	}
	if got.Blocked || !got.Pending {
		t.Fatalf("status = %+v: a file the policy will verify on its next pull has no verdict yet", got)
	}
}

func TestRegistrySignatureForDetail_NeverReachesAnUpstream(t *testing.T) {
	env := newSignatureEnv(t)
	env.signature(true)
	env.signature(false)
	if n := env.packuments.Load(); n != 0 {
		t.Fatalf("the detail page made %d upstream requests, want 0", n)
	}
}

func TestRegistrySignatureForDetail_PolicyErrorIsAnErrorRowNotAFailedPage(t *testing.T) {
	env := newSignatureEnv(t)
	env.deps.Gateway.Signature = sigPolicy{err: errors.New("boom")}
	env.record(t, signature.Record{State: signature.StateVerified})
	if got := env.signature(true); got == nil || got.State != "error" {
		t.Fatalf("status = %+v, want an error row", got)
	}
}

func TestRegistrySignatureForDetail_OnlyForMirrorsWhoseRegistrySigns(t *testing.T) {
	env := newSignatureEnv(t)

	// No recorder: nothing was verified.
	env.deps.Gateway.Signatures = nil
	if got := env.signature(true); got != nil {
		t.Fatalf("no recorder, status = %+v", got)
	}
	env.deps.Gateway.Signatures = signature.New(nil)

	hosted, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: ecosystem.NPM, Kind: registries.KindHosted, Slug: "npm-hosted-sig", DisplayName: "hosted"})
	if err != nil {
		t.Fatal(err)
	}
	env.rec.UpstreamID = hosted.ID
	if got := env.signature(true); got != nil {
		t.Fatalf("a hosted package has no upstream to verify: %+v", got)
	}

	// A mirror of an ecosystem whose registry does not sign its metadata.
	cargo, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: ecosystem.Cargo, Kind: registries.KindMirror, Slug: "cargo-sig", DisplayName: "cargo", UpstreamURL: "https://index.crates.io"})
	if err != nil {
		t.Fatal(err)
	}
	env.rec = catalog.Record{Ecosystem: "cargo", Name: "serde", Path: "serde-1.0.0.crate", UpstreamID: cargo.ID}
	if got := env.signature(true); got != nil {
		t.Fatalf("an ecosystem that does not sign must not report a signature: %+v", got)
	}
}

// A package from the public npm registry has a build attestation record beside
// its registry signature; a private registry has none to report.
func TestUpstreamAttestationForDetail(t *testing.T) {
	env := newSignatureEnv(t)
	ctx := context.Background()
	principal := auth.Principal{TenantID: "t1", OrganizationID: "o1"}

	public, err := env.store.Create(ctx, registries.Registry{TenantID: "t1", Ecosystem: ecosystem.NPM, Kind: registries.KindMirror, Slug: "npm-public", DisplayName: "npm", UpstreamURL: "https://registry.npmjs.org"})
	if err != nil {
		t.Fatal(err)
	}
	env.rec = catalog.Record{Ecosystem: "npm", Name: "sigstore", Version: "3.0.0", Path: "sigstore/-/sigstore-3.0.0.tgz", UpstreamID: public.ID, StorageKey: sigKey}

	// Cached before attestations were checked.
	got := upstreamAttestationForDetail(ctx, env.deps, principal, "t1", env.rec, false)
	if got == nil || got.State != "not_recorded" || got.Scheme != "attestation" || got.Policy != "" {
		t.Fatalf("before = %+v", got)
	}

	at := time.Now().UTC().Truncate(time.Second)
	if err := env.deps.Gateway.Signatures.SaveAttestation(ctx, "t1", sigKey, signature.Record{State: signature.StateVerified, Scheme: "attestation", KeyID: "https://github.com/sigstore/sigstore-js/.github/workflows/release.yml@refs/heads/main", VerifiedAt: at}); err != nil {
		t.Fatal(err)
	}
	got = upstreamAttestationForDetail(ctx, env.deps, principal, "t1", env.rec, false)
	if got == nil || got.State != "verified" || got.KeyID == "" || got.VerifiedAt == nil || got.Blocked {
		t.Fatalf("after = %+v", got)
	}
	// It is separate from the registry signature, which has no record here.
	if rs := env.signature(true); rs == nil || rs.State != "not_recorded" {
		t.Fatalf("registry signature = %+v", rs)
	}

	private, err := env.store.Create(ctx, registries.Registry{TenantID: "t1", Ecosystem: ecosystem.NPM, Kind: registries.KindMirror, Slug: "npm-private", DisplayName: "private", UpstreamURL: "https://npm.internal.example"})
	if err != nil {
		t.Fatal(err)
	}
	env.rec.UpstreamID = private.ID
	if got := upstreamAttestationForDetail(ctx, env.deps, principal, "t1", env.rec, false); got != nil {
		t.Fatalf("a private registry reports %+v", got)
	}
}

// A Docker mirror's image has a build attestation (a keyless cosign signature,
// or SLSA provenance) beside its key-based registry signature, and the detail
// reports it with the provenance its certificate names.
func TestUpstreamAttestationForDetail_DockerMirror(t *testing.T) {
	env := newSignatureEnv(t)
	ctx := context.Background()
	principal := auth.Principal{TenantID: "t1", OrganizationID: "o1"}
	ghcr, err := env.store.Create(ctx, registries.Registry{TenantID: "t1", Ecosystem: ecosystem.Docker, Kind: registries.KindMirror, Slug: "ghcr-att", DisplayName: "ghcr", UpstreamURL: "https://ghcr.io"})
	if err != nil {
		t.Fatal(err)
	}
	digest := "sha256:" + strings.Repeat("a", 64)
	env.rec = catalog.Record{Ecosystem: "docker", Name: "actions/actions-runner", Path: "manifests/" + digest, UpstreamID: ghcr.ID, StorageKey: sigKey}

	prov := &registry.Provenance{Repository: "https://github.com/actions/runner", PredicateType: "https://slsa.dev/provenance/v1"}
	if err := env.deps.Gateway.Signatures.SaveAttestation(ctx, "t1", sigKey, signature.Record{State: signature.StateVerified, Scheme: "attestation", KeyID: "https://github.com/actions/runner/.github/workflows/release.yml@refs/heads/main", Provenance: prov, VerifiedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	got := upstreamAttestationForDetail(ctx, env.deps, principal, "t1", env.rec, false)
	if got == nil || got.State != "verified" || got.Scheme != "attestation" || got.Provenance == nil || got.Provenance.Repository != prov.Repository {
		t.Fatalf("docker mirror: upstream attestation = %+v", got)
	}
}

// Provenance goes out only with a verified record: a file whose attestation
// failed has no build to describe.
func TestStatusFromRecord_ProvenanceOnlyWhenVerified(t *testing.T) {
	prov := &registry.Provenance{Repository: "https://github.com/o/r", Commit: "f4bc676", Workflow: ".github/workflows/release.yml"}
	st := func(state signature.State) cache.SignatureStatus {
		return cache.SignatureStatus{Scheme: registry.SchemeAttestation, Recorded: true, Record: signature.Record{State: state, Provenance: prov}}
	}
	got := statusFromRecord(st(signature.StateVerified))
	if got.Provenance == nil || got.Provenance.Repository != prov.Repository || got.Provenance.Commit != prov.Commit || got.Provenance.Workflow != prov.Workflow {
		t.Fatalf("verified: provenance = %+v", got.Provenance)
	}
	if got := statusFromRecord(st(signature.StateInvalid)); got.Provenance != nil {
		t.Fatalf("invalid: provenance = %+v, want none", got.Provenance)
	}
	if got := statusFromRecord(cache.SignatureStatus{Scheme: registry.SchemeAttestation}); got.Provenance != nil {
		t.Fatalf("not recorded: provenance = %+v, want none", got.Provenance)
	}
}

// The public PyPI index publishes attestations, so a file mirrored from it is
// reported as attested, or as not yet checked; a private index is not asked.
func TestRegistrySignatureForDetail_PyPIReportsAttestations(t *testing.T) {
	env := newSignatureEnv(t)
	env.deps.Gateway.Signatures = signature.New(nil)

	public, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: ecosystem.PyPI, Kind: registries.KindMirror, Slug: "pypi-public", DisplayName: "pypi", UpstreamURL: "https://pypi.org"})
	if err != nil {
		t.Fatal(err)
	}
	env.rec = catalog.Record{Ecosystem: "pypi", Name: "pip", Path: "https/files.pythonhosted.org/p/pip-25.2-py3-none-any.whl", UpstreamID: public.ID}
	if got := env.signature(true); got == nil || got.Scheme != "attestation" {
		t.Fatalf("public PyPI: status = %+v, want the attestation scheme", got)
	}
	// The attestation is the registry signature here, so it is not repeated.
	principal := auth.Principal{TenantID: "t1", OrganizationID: "o1"}
	if got := upstreamAttestationForDetail(context.Background(), env.deps, principal, "t1", env.rec, true); got != nil {
		t.Fatalf("public PyPI: upstream attestation = %+v, want none", got)
	}

	private, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: ecosystem.PyPI, Kind: registries.KindMirror, Slug: "pypi-private", DisplayName: "private", UpstreamURL: "https://pypi.internal.example"})
	if err != nil {
		t.Fatal(err)
	}
	env.rec.UpstreamID = private.ID
	if got := env.signature(true); got != nil {
		t.Fatalf("a private index has no attestations to check: %+v", got)
	}
}

// goSignatureEnv adds a Go mirror (whose adapter judges a module on its own bytes
// against the checksum database) to newSignatureEnv.
func goSignatureEnv(t *testing.T, path string) *detailAgeEnv {
	t.Helper()
	env := newSignatureEnv(t)
	reg, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: ecosystem.Go, Kind: registries.KindMirror, Slug: "go-sig", DisplayName: "go", UpstreamURL: "https://proxy.golang.org"})
	if err != nil {
		t.Fatal(err)
	}
	env.rec = catalog.Record{Ecosystem: "go", Name: "example.com/m", Version: "v1.0.0", Path: path, UpstreamID: reg.ID, StorageKey: "t1/go/example.com/m/v1.0.0/" + path}
	return env
}

func TestRegistrySignatureForDetail_GoModuleReportsTheChecksumDatabase(t *testing.T) {
	env := goSignatureEnv(t, "zip")
	if err := env.deps.Gateway.Signatures.Save(context.Background(), "t1", env.rec.StorageKey, signature.Record{
		State: signature.StateVerified, Scheme: "checksum_database", KeyID: "sum.golang.org", VerifiedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	got := env.signature(false)
	if got == nil || got.State != "verified" || got.Scheme != "checksum_database" || got.KeyID != "sum.golang.org" {
		t.Fatalf("status = %+v", got)
	}
}

// A module cached before anything was recorded still says which check applies.
func TestRegistrySignatureForDetail_GoModuleNotRecordedYetStillNamesItsScheme(t *testing.T) {
	env := goSignatureEnv(t, "mod")
	got := env.signature(true)
	if got == nil || got.State != "not_recorded" || got.Scheme != "checksum_database" {
		t.Fatalf("status = %+v", got)
	}
}

// The checksum database has nothing to say about a module's .info file.
func TestRegistrySignatureForDetail_GoInfoFileHasNoStatus(t *testing.T) {
	env := goSignatureEnv(t, "info")
	if got := env.signature(true); got != nil {
		t.Fatalf("status = %+v, want none for a file the database publishes nothing about", got)
	}
}

func TestRegistrySignatureForDetail_NpmReportsTheSignatureScheme(t *testing.T) {
	env := newSignatureEnv(t)
	got := env.signature(false)
	if got == nil || got.Scheme != "signature" {
		t.Fatalf("status = %+v, want scheme signature even before anything is recorded", got)
	}
	env.record(t, signature.Record{State: signature.StateVerified, Scheme: "signature", VerifiedAt: time.Now()})
	if got := env.signature(false); got == nil || got.Scheme != "signature" {
		t.Fatalf("status = %+v", got)
	}
}
