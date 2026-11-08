package postgres_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/ocibuild"
	ocibuildpg "github.com/kurra-dev/kurra/internal/ocibuild/postgres"
	"github.com/kurra-dev/kurra/internal/ociimage"
	ociimagepg "github.com/kurra-dev/kurra/internal/ociimage/postgres"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

const (
	repo          = "library/nginx"
	parserVersion = 1
)

type fixture struct {
	db       *bun.DB
	store    *ocibuildpg.Store
	images   *ociimagepg.Store
	tenantID string
	mirrorID string
	// other is a second tenant's mirror of the same repository.
	otherTenantID string
	otherMirrorID string
}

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
	t.Cleanup(func() { _ = database.Close() })
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	rbacStore := rbacpg.New(database)
	tenancyStore := tenancypg.New(database, rbacStore)
	registryStore := registriespg.New(database, registries.BaseDomain("registry.example.com"))
	organization, err := orgpg.New(database).CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	mirror := func() (string, string) {
		tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Acme", uniqueSlug("tenant"))
		if err != nil {
			t.Fatalf("CreateTenant: %v", err)
		}
		reg, err := registryStore.Create(ctx, registries.Registry{
			TenantID: tenant.ID, Ecosystem: ecosystem.Docker, Kind: registries.KindMirror,
			Slug: uniqueSlug("hub"), DisplayName: "hub", UpstreamURL: "https://registry.example.test",
		})
		if err != nil {
			t.Fatalf("Create registry: %v", err)
		}
		return tenant.ID, reg.ID
	}
	f := fixture{db: database, store: ocibuildpg.New(database), images: ociimagepg.New(database)}
	f.tenantID, f.mirrorID = mirror()
	f.otherTenantID, f.otherMirrorID = mirror()
	return f
}

func (f fixture) key(digest string) ocibuild.Key {
	return ocibuild.Key{TenantID: f.tenantID, RegistryID: f.mirrorID, Name: repo, Digest: digest}
}

func TestRequest_EnqueuesOnceAndOverlaysAnnotations(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	platform, arm, bare := digest("amd64"), digest("arm"), digest("bare")

	err := f.store.NoteAnnotations(ctx, f.tenantID, f.mirrorID, repo, map[string]ocibuild.Annotations{
		platform: {BaseName: "debian:trixie-slim", Source: "https://github.com/nginx/docker-nginx.git"},
		arm:      {BaseName: "debian:trixie-slim"},
		bare:     {},
	})
	if err != nil {
		t.Fatalf("NoteAnnotations: %v", err)
	}
	rec, found, err := f.store.Get(ctx, f.key(platform))
	if err != nil || !found {
		t.Fatalf("Get after NoteAnnotations: found=%v err=%v", found, err)
	}
	if rec.State != ocibuild.StatePending || !rec.RequestedAt.IsZero() {
		t.Fatalf("noted row: state %q requested %v, want pending and not requested", rec.State, rec.RequestedAt)
	}
	if _, found, _ := f.store.Get(ctx, f.key(bare)); found {
		t.Fatal("a child with no annotations got a row")
	}

	enqueue, err := f.store.Request(ctx, f.key(platform), ocibuild.Annotations{Source: "https://example.test/override", Revision: "abc"}, parserVersion)
	if err != nil || !enqueue {
		t.Fatalf("first Request: enqueue=%v err=%v, want true", enqueue, err)
	}
	if enqueue, err := f.store.Request(ctx, f.key(platform), ocibuild.Annotations{}, parserVersion); err != nil || enqueue {
		t.Fatalf("second Request: enqueue=%v err=%v, want false", enqueue, err)
	}
	rec, _, _ = f.store.Get(ctx, f.key(platform))
	want := ocibuild.Annotations{BaseName: "debian:trixie-slim", Source: "https://example.test/override", Revision: "abc"}
	if rec.Ann != want {
		t.Fatalf("annotations = %+v, want %+v", rec.Ann, want)
	}

	// The index's annotations never replace what the platform manifest set.
	if err := f.store.NoteAnnotations(ctx, f.tenantID, f.mirrorID, repo, map[string]ocibuild.Annotations{
		platform: {BaseName: "other:base", Source: "https://example.test/index"},
	}); err != nil {
		t.Fatalf("NoteAnnotations again: %v", err)
	}
	if rec, _, _ = f.store.Get(ctx, f.key(platform)); rec.Ann != want {
		t.Fatalf("annotations after a second index = %+v, want %+v", rec.Ann, want)
	}

	// A Request for a row never requested enqueues even though the row exists.
	if enqueue, err := f.store.Request(ctx, f.key(arm), ocibuild.Annotations{}, parserVersion); err != nil || !enqueue {
		t.Fatalf("Request of a noted row: enqueue=%v err=%v, want true", enqueue, err)
	}
}

func TestRequest_RequeuesByState(t *testing.T) {
	f := setup(t)
	ctx := context.Background()

	cases := []struct {
		state   ocibuild.State
		parser  int
		requeue bool
	}{
		{ocibuild.StateNotCached, parserVersion, false},
		{ocibuild.StateSkipped, parserVersion, true},
		{ocibuild.StateFetched, parserVersion, false},
		{ocibuild.StateFetched, parserVersion - 1, true},
		{ocibuild.StateNone, parserVersion, false},
		{ocibuild.StateError, parserVersion, false},
	}
	for i, tc := range cases {
		k := f.key(digest("requeue-" + strconv.Itoa(i)))
		if _, err := f.store.Request(ctx, k, ocibuild.Annotations{}, parserVersion); err != nil {
			t.Fatalf("Request: %v", err)
		}
		if err := f.store.Save(ctx, ocibuild.Record{Key: k, State: tc.state, ParserVersion: tc.parser, CheckedAt: time.Now()}); err != nil {
			t.Fatalf("Save: %v", err)
		}
		enqueue, err := f.store.Request(ctx, k, ocibuild.Annotations{}, parserVersion)
		if err != nil || enqueue != tc.requeue {
			t.Errorf("%s at parser %d: enqueue=%v err=%v, want %v", tc.state, tc.parser, enqueue, err, tc.requeue)
		}
		if rec, _, _ := f.store.Get(ctx, k); tc.requeue && rec.State != ocibuild.StatePending {
			t.Errorf("%s requeued: state %q, want pending", tc.state, rec.State)
		}
	}

	// A pending row is requested again once stale, a not-cached one ten
	// minutes later, an error row a day later.
	stale := f.key(digest("stale"))
	failed := f.key(digest("failed"))
	uncached := f.key(digest("uncached"))
	for _, k := range []ocibuild.Key{stale, failed, uncached} {
		if _, err := f.store.Request(ctx, k, ocibuild.Annotations{}, parserVersion); err != nil {
			t.Fatalf("Request: %v", err)
		}
	}
	if err := f.store.Save(ctx, ocibuild.Record{Key: failed, State: ocibuild.StateError, ParserVersion: parserVersion, CheckedAt: time.Now().Add(-25 * time.Hour)}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := f.store.Save(ctx, ocibuild.Record{Key: uncached, State: ocibuild.StateNotCached, ParserVersion: parserVersion, CheckedAt: time.Now().Add(-11 * time.Minute)}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if _, err := f.db.NewRaw("UPDATE oci_image_build_info SET requested_at = now() - interval '1 hour' WHERE manifest_digest = ?", stale.Digest).Exec(ctx); err != nil {
		t.Fatalf("age row: %v", err)
	}
	for _, k := range []ocibuild.Key{stale, failed, uncached} {
		if enqueue, err := f.store.Request(ctx, k, ocibuild.Annotations{}, parserVersion); err != nil || !enqueue {
			t.Errorf("Request of %s: enqueue=%v err=%v, want true", k.Digest, enqueue, err)
		}
	}
}

func TestStore_TenantIsolation(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	platform := digest("isolated")

	if _, err := f.store.Request(ctx, f.key(platform), ocibuild.Annotations{BaseName: "debian"}, parserVersion); err != nil {
		t.Fatalf("Request: %v", err)
	}
	// Another tenant naming this tenant's registry changes nothing.
	intruder := ocibuild.Key{TenantID: f.otherTenantID, RegistryID: f.mirrorID, Name: repo, Digest: platform}
	if enqueue, err := f.store.Request(ctx, intruder, ocibuild.Annotations{BaseName: "evil"}, parserVersion); err != nil || enqueue {
		t.Fatalf("cross-tenant Request: enqueue=%v err=%v, want false", enqueue, err)
	}
	if err := f.store.NoteAnnotations(ctx, f.otherTenantID, f.mirrorID, repo, map[string]ocibuild.Annotations{platform: {Source: "evil"}}); err != nil {
		t.Fatalf("cross-tenant NoteAnnotations: %v", err)
	}
	if err := f.store.Save(ctx, ocibuild.Record{Key: intruder, State: ocibuild.StateMalformed}); err != nil {
		t.Fatalf("cross-tenant Save: %v", err)
	}
	if _, found, _ := f.store.Get(ctx, intruder); found {
		t.Fatal("Get with another tenant found the row")
	}
	rec, _, _ := f.store.Get(ctx, f.key(platform))
	if rec.Ann != (ocibuild.Annotations{BaseName: "debian"}) || rec.State != ocibuild.StatePending {
		t.Fatalf("row after cross-tenant writes: %+v", rec)
	}

	// The same repository on the other tenant's mirror is its own row.
	other := ocibuild.Key{TenantID: f.otherTenantID, RegistryID: f.otherMirrorID, Name: repo, Digest: platform}
	if enqueue, err := f.store.Request(ctx, other, ocibuild.Annotations{}, parserVersion); err != nil || !enqueue {
		t.Fatalf("Request on the other mirror: enqueue=%v err=%v, want true", enqueue, err)
	}
	for _, tc := range []struct{ tenant, registry string }{{f.tenantID, f.mirrorID}, {f.otherTenantID, f.otherMirrorID}} {
		recs, err := f.store.List(ctx, tc.tenant, repo, platform)
		if err != nil || len(recs) != 1 || recs[0].RegistryID != tc.registry {
			t.Fatalf("List for tenant %s = %+v, %v; want its own mirror's row only", tc.tenant, recs, err)
		}
	}
	if err := f.store.ForgetRegistry(ctx, f.tenantID, f.mirrorID); err != nil {
		t.Fatalf("ForgetRegistry: %v", err)
	}
	if _, found, _ := f.store.Get(ctx, f.key(platform)); found {
		t.Fatal("row survived ForgetRegistry")
	}
	if _, found, _ := f.store.Get(ctx, other); !found {
		t.Fatal("ForgetRegistry deleted the other mirror's row")
	}
}

func TestSave_RoundTrip(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	k := f.key(digest("saved"))
	if _, err := f.store.Request(ctx, k, ocibuild.Annotations{BaseName: "debian:trixie-slim"}, parserVersion); err != nil {
		t.Fatalf("Request: %v", err)
	}
	att := &ocibuild.Attestation{
		ManifestDigest: digest("att"), StatementDigest: digest("statement"),
		PredicateType: "https://slsa.dev/provenance/v0.2", BuilderID: "https://github.com/docker-library",
		SourceRepository: "https://github.com/nginx/docker-nginx", SourceRef: "6fabb4c9", SourcePath: "mainline/debian",
		Materials:  []ocibuild.Material{{Ref: "tianon/buildkit:0.16", Digest: digest("frontend"), Frontend: true}},
		Dockerfile: "FROM debian:trixie-slim\n", SubjectMatches: true,
	}
	checked := time.Now().UTC().Truncate(time.Microsecond)
	if err := f.store.Save(ctx, ocibuild.Record{Key: k, State: ocibuild.StateFetched, Att: att, Attempts: 1, ParserVersion: parserVersion, CheckedAt: checked}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	rec, _, err := f.store.Get(ctx, k)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if rec.State != ocibuild.StateFetched || rec.Att == nil || rec.Ann.BaseName != "debian:trixie-slim" || !rec.CheckedAt.Equal(checked) || rec.Attempts != 1 {
		t.Fatalf("saved record = %+v", rec)
	}
	if rec.Att.Dockerfile != att.Dockerfile || rec.Att.SourcePath != att.SourcePath || len(rec.Att.Materials) != 1 || rec.Att.Materials[0] != att.Materials[0] || !rec.Att.SubjectMatches {
		t.Fatalf("saved attestation = %+v", rec.Att)
	}

	// A later outcome without an attestation clears it.
	if err := f.store.Save(ctx, ocibuild.Record{Key: k, State: ocibuild.StateNone, ParserVersion: parserVersion, CheckedAt: checked}); err != nil {
		t.Fatalf("Save none: %v", err)
	}
	if rec, _, _ = f.store.Get(ctx, k); rec.Att != nil || rec.State != ocibuild.StateNone || rec.StatementDigest != "" {
		t.Fatalf("record after none = %+v", rec)
	}

	// A read that stopped short keeps the digests it found, and they survive
	// the row being requested again.
	att0, stmt0 := digest("att0"), digest("stmt0")
	if err := f.store.Save(ctx, ocibuild.Record{Key: k, State: ocibuild.StateNotCached, AttestationDigest: att0, StatementDigest: stmt0, ParserVersion: parserVersion, CheckedAt: checked}); err != nil {
		t.Fatalf("Save not_cached: %v", err)
	}
	if _, err := f.store.Request(ctx, k, ocibuild.Annotations{}, parserVersion+1); err != nil {
		t.Fatalf("Request: %v", err)
	}
	if rec, _, _ = f.store.Get(ctx, k); rec.State != ocibuild.StatePending || rec.AttestationDigest != att0 || rec.StatementDigest != stmt0 {
		t.Fatalf("record after a new request = %+v; want pending with the digests kept", rec)
	}
}

func TestAttestationFor(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	amd64, arm64, att := digest("af-amd64"), digest("af-arm64"), digest("af-att")
	index := []ociimage.ManifestEntry{
		{Role: ociimage.RoleManifest, Position: 0, Digest: amd64, Platform: "linux/amd64"},
		{Role: ociimage.RoleManifest, Position: 1, Digest: att, Platform: "unknown/unknown", RefDigest: amd64},
		{Role: ociimage.RoleManifest, Position: 2, Digest: arm64, Platform: "linux/arm64"},
	}
	if err := f.images.RecordManifest(ctx, f.tenantID, f.mirrorID, "docker", repo, digest("af-index"), index); err != nil {
		t.Fatalf("RecordManifest: %v", err)
	}
	// An index recorded before the link was kept.
	old := digest("old-amd64")
	if err := f.images.RecordManifest(ctx, f.tenantID, f.mirrorID, "docker", repo, digest("old-index"), []ociimage.ManifestEntry{
		{Role: ociimage.RoleManifest, Position: 0, Digest: old, Platform: "linux/amd64"},
		{Role: ociimage.RoleManifest, Position: 1, Digest: digest("old-att"), Platform: "unknown/unknown"},
	}); err != nil {
		t.Fatalf("RecordManifest: %v", err)
	}

	cases := []struct {
		name string
		k    ocibuild.Key
		want ocibuild.Link
	}{
		{"linked", f.key(amd64), ocibuild.Link{AttestationDigest: att, ParentSeen: true}},
		{"no attestation", f.key(arm64), ocibuild.Link{ParentSeen: true}},
		{"recorded before the link", f.key(old), ocibuild.Link{ParentSeen: true, Unlinked: true}},
		{"no parent", f.key(digest("orphan")), ocibuild.Link{}},
		{"other tenant", ocibuild.Key{TenantID: f.otherTenantID, RegistryID: f.mirrorID, Name: repo, Digest: amd64}, ocibuild.Link{}},
	}
	for _, tc := range cases {
		got, err := f.store.AttestationFor(ctx, tc.k)
		if err != nil || got != tc.want {
			t.Errorf("%s: AttestationFor = %+v, %v; want %+v", tc.name, got, err, tc.want)
		}
	}
}

func digest(seed string) string {
	sum := sha256.Sum256([]byte(seed + uniqueSlug("")))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func uniqueSlug(prefix string) string {
	return prefix + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}
