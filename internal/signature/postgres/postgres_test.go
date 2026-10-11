package postgres_test

import (
	"context"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uptrace/bun"

	catalogpg "github.com/kurra-dev/kurra/internal/catalog/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signature"
	signaturepg "github.com/kurra-dev/kurra/internal/signature/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

type fixture struct {
	db       *bun.DB
	store    *signaturepg.Store
	catalog  *catalogpg.Store
	registry *registriespg.Store
	tenantID string
}

var seq atomic.Int64

// setup self-skips without KURRA_TEST_DATABASE_URL, like every other
// internal/*/postgres package's tests.
func setup(t *testing.T) fixture {
	t.Helper()
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	organization, err := orgpg.New(database).CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Team", fmt.Sprintf("sig-%d-%d", time.Now().UnixNano(), seq.Add(1)))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	return fixture{
		db:       database,
		store:    signaturepg.New(database),
		catalog:  catalogpg.New(database),
		registry: registriespg.New(database, ""),
		tenantID: tenant.ID,
	}
}

func (f fixture) cache(t *testing.T, key, sri string) {
	t.Helper()
	art := registry.Artifact{Ecosystem: "npm", Name: "lodash", Version: "4.17.21", Path: "lodash/-/lodash-4.17.21.tgz"}
	if err := f.catalog.RecordCache(context.Background(), f.tenantID, key, art, 10, "sha256", "sha1", sri); err != nil {
		t.Fatalf("RecordCache: %v", err)
	}
}

func TestRecord_RoundTripAndStaleness(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	key := f.tenantID + "/npm/lodash/4.17.21"
	verifiedAt := time.Now().UTC().Truncate(time.Microsecond)

	if _, ok, err := f.store.Get(ctx, f.tenantID, key); err != nil || ok {
		t.Fatalf("Get before anything is cached = %v, %v", ok, err)
	}

	f.cache(t, key, "sha512-first")
	if _, ok, _ := f.store.Get(ctx, f.tenantID, key); ok {
		t.Fatal("a file nothing was recorded for has no record")
	}

	want := signature.Record{State: signature.StateVerified, KeyID: "SHA256:abc", VerifiedAt: verifiedAt}
	if err := f.store.Put(ctx, f.tenantID, key, want); err != nil {
		t.Fatal(err)
	}
	got, ok, err := f.store.Get(ctx, f.tenantID, key)
	if err != nil || !ok {
		t.Fatalf("Get = %v, %v", ok, err)
	}
	if got.State != want.State || got.KeyID != want.KeyID || !got.VerifiedAt.Equal(verifiedAt) {
		t.Fatalf("record = %+v, want %+v", got, want)
	}

	// Re-recording the same bytes keeps the judgement.
	f.cache(t, key, "sha512-first")
	if _, ok, _ := f.store.Get(ctx, f.tenantID, key); !ok {
		t.Fatal("re-caching the same bytes dropped the record")
	}

	// Replacing the bytes leaves a judgement about other bytes behind.
	f.cache(t, key, "sha512-second")
	if _, ok, _ := f.store.Get(ctx, f.tenantID, key); ok {
		t.Fatal("a record judged against replaced bytes must be ignored")
	}
}

// The attestation record sits beside the first, is judged against the same
// bytes, and neither disturbs the other.
func TestAttestationRecord_IsSeparateAndGoesStaleWithTheFile(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	key := f.tenantID + "/npm/sigstore/3.0.0"
	f.cache(t, key, "sha512-A")

	if _, ok, err := f.store.GetAttestation(ctx, f.tenantID, key); err != nil || ok {
		t.Fatalf("before any: ok=%v err=%v", ok, err)
	}
	first := signature.Record{State: signature.StateVerified, Scheme: registry.SchemeSignature, KeyID: "SHA256:key", VerifiedAt: time.Now().UTC().Truncate(time.Microsecond)}
	att := signature.Record{State: signature.StateVerified, Scheme: registry.SchemeAttestation, KeyID: "https://github.com/o/r/.github/workflows/release.yml@refs/tags/v1", VerifiedAt: first.VerifiedAt}
	if err := f.store.Put(ctx, f.tenantID, key, first); err != nil {
		t.Fatal(err)
	}
	if err := f.store.PutAttestation(ctx, f.tenantID, key, att); err != nil {
		t.Fatal(err)
	}

	got, ok, err := f.store.GetAttestation(ctx, f.tenantID, key)
	if err != nil || !ok || got != att {
		t.Fatalf("attestation = %+v, %v, %v", got, ok, err)
	}
	if rec, ok, err := f.store.Get(ctx, f.tenantID, key); err != nil || !ok || rec != first {
		t.Fatalf("registry signature record changed: %+v, %v, %v", rec, ok, err)
	}

	// Replacing the file's bytes makes the judgement stale.
	f.cache(t, key, "sha512-B")
	if _, ok, _ := f.store.GetAttestation(ctx, f.tenantID, key); ok {
		t.Fatal("an attestation record outlived the bytes it was judged against")
	}
}

func TestRecord_KeepsItsScheme(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	key := f.tenantID + "/go/example.com/m/v1.0.0/zip"
	f.cache(t, key, "sha512-x")

	if err := f.store.Put(ctx, f.tenantID, key, signature.Record{State: signature.StateVerified, Scheme: "checksum_database", KeyID: "sum.golang.org", VerifiedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	got, ok, err := f.store.Get(ctx, f.tenantID, key)
	if err != nil || !ok || got.Scheme != "checksum_database" {
		t.Fatalf("record = %+v, %v, %v", got, ok, err)
	}

	// A record kept before schemes existed was always a signature.
	if _, err := f.db.ExecContext(ctx, `UPDATE cached_artifacts SET sig_scheme = '' WHERE storage_key = ?`, key); err != nil {
		t.Fatal(err)
	}
	got, _, _ = f.store.Get(ctx, f.tenantID, key)
	if got.Scheme != "signature" {
		t.Fatalf("scheme = %q, want an old record read as a signature", got.Scheme)
	}
}

// Where a verified attestation says the file was built is kept with each of the
// two records, and a record kept without it reads back with none.
func TestRecord_KeepsProvenance(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	key := f.tenantID + "/pypi/certifi/2026.7.22"
	f.cache(t, key, "sha512-p")
	index := int64(42)
	signed := time.Now().UTC().Truncate(time.Microsecond)
	prov := &registry.Provenance{Repository: "https://github.com/o/r", Commit: "f4bc676", Workflow: ".github/workflows/release.yml", LogIndex: &index, SignedAt: &signed}

	if err := f.store.Put(ctx, f.tenantID, key, signature.Record{State: signature.StateVerified, Scheme: registry.SchemeAttestation, VerifiedAt: signed, Provenance: prov}); err != nil {
		t.Fatal(err)
	}
	got, ok, err := f.store.Get(ctx, f.tenantID, key)
	if err != nil || !ok || got.Provenance == nil {
		t.Fatalf("record = %+v, %v, %v", got, ok, err)
	}
	p := got.Provenance
	if p.Repository != prov.Repository || p.Commit != prov.Commit || p.Workflow != prov.Workflow || p.LogIndex == nil || *p.LogIndex != index || p.SignedAt == nil || !p.SignedAt.Equal(signed) {
		t.Fatalf("provenance = %+v, want %+v", p, prov)
	}
	if _, ok, _ := f.store.GetAttestation(ctx, f.tenantID, key); ok {
		t.Fatal("the registry signature record's provenance leaked into the attestation record")
	}

	if err := f.store.PutAttestation(ctx, f.tenantID, key, signature.Record{State: signature.StateVerified, Scheme: registry.SchemeAttestation, VerifiedAt: signed}); err != nil {
		t.Fatal(err)
	}
	att, ok, err := f.store.GetAttestation(ctx, f.tenantID, key)
	if err != nil || !ok || att.Provenance != nil {
		t.Fatalf("attestation = %+v, %v, %v, want no provenance", att, ok, err)
	}
}

func TestRecord_IsTenantScoped(t *testing.T) {
	f := setup(t)
	other := setup(t)
	ctx := context.Background()
	key := f.tenantID + "/npm/lodash/4.17.21"
	f.cache(t, key, "sha512-x")
	if err := f.store.Put(ctx, f.tenantID, key, signature.Record{State: signature.StateVerified, VerifiedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := f.store.Get(ctx, other.tenantID, key); ok {
		t.Fatal("another tenant read this tenant's record")
	}
}

func TestPut_NoCatalogRowIsNotAnError(t *testing.T) {
	f := setup(t)
	if err := f.store.Put(context.Background(), f.tenantID, "missing", signature.Record{State: signature.StateVerified, VerifiedAt: time.Now()}); err != nil {
		t.Fatalf("Put for a file with no catalog row = %v, want nil", err)
	}
}

func TestKeys_RoundTrip(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	reg, err := f.registry.Create(ctx, registries.Registry{
		TenantID: f.tenantID, Ecosystem: "npm", Kind: registries.KindMirror,
		Slug: fmt.Sprintf("npm-%d", seq.Add(1)), DisplayName: "npm", UpstreamURL: "https://registry.npmjs.org",
	})
	if err != nil {
		t.Fatalf("create registry: %v", err)
	}

	if _, _, ok, err := f.store.Keys(ctx, f.tenantID, reg.ID); err != nil || ok {
		t.Fatalf("Keys before any are stored = %v, %v", ok, err)
	}

	expires := time.Date(2025, 1, 29, 0, 0, 0, 0, time.UTC)
	fetchedAt := time.Now().UTC().Truncate(time.Microsecond)
	keys := []registry.SigningKey{
		{ID: "old", Algorithm: "ecdsa-sha2-nistp256", PublicKey: []byte{1, 2, 3}, Expires: expires},
		{ID: "current", Algorithm: "ecdsa-sha2-nistp256", PublicKey: []byte{4, 5, 6}},
	}
	for range 2 { // the second write replaces the first
		if err := f.store.PutKeys(ctx, f.tenantID, reg.ID, keys, fetchedAt); err != nil {
			t.Fatal(err)
		}
	}
	got, at, ok, err := f.store.Keys(ctx, f.tenantID, reg.ID)
	if err != nil || !ok {
		t.Fatalf("Keys = %v, %v", ok, err)
	}
	if !at.Equal(fetchedAt) || len(got) != 2 || got[0].ID != "old" || !got[0].Expires.Equal(expires) || string(got[1].PublicKey) != string([]byte{4, 5, 6}) {
		t.Fatalf("keys = %+v at %v", got, at)
	}
}
