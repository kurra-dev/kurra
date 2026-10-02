package reaper_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/npmpackage"
	npmpackagepg "github.com/kurra-dev/kurra/internal/npmpackage/postgres"
	"github.com/kurra-dev/kurra/internal/npmpackage/reaper"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

type fakeStore struct {
	claims    []npmpackage.PendingClaim
	cutoff    time.Time
	reapOK    map[string]bool
	reapErr   map[string]error
	blobFails bool
}

func (f *fakeStore) ListStalePending(_ context.Context, cutoff time.Time, limit int) ([]npmpackage.PendingClaim, error) {
	f.cutoff = cutoff
	return f.claims, nil
}

func (f *fakeStore) ReapPending(ctx context.Context, c npmpackage.PendingClaim, _ time.Time, deleteBlob func(context.Context) error) (bool, error) {
	if err := f.reapErr[c.ID]; err != nil {
		return false, err
	}
	if !f.reapOK[c.ID] {
		return false, nil
	}
	return true, deleteBlob(ctx)
}

type recordingAudit struct{ events []audit.Event }

func (r *recordingAudit) Record(_ context.Context, e audit.Event) error {
	r.events = append(r.events, e)
	return nil
}

// The job asks for claims older than the grace period, deletes the claim's
// own tarball key for the ones the store reaps, audits each, and counts the
// skipped and failed ones without stopping.
func TestJob_Run(t *testing.T) {
	now := time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC)
	claim := func(id, name string) npmpackage.PendingClaim {
		return npmpackage.PendingClaim{ID: id, TenantID: "t1", RegistryID: "r1", Name: name, Version: "1.0.0", Since: now.Add(-time.Hour)}
	}
	store := &fakeStore{
		claims:  []npmpackage.PendingClaim{claim("a", "left-pad"), claim("b", "@acme/widget"), claim("c", "gone"), claim("d", "broken")},
		reapOK:  map[string]bool{"a": true, "b": true},
		reapErr: map[string]error{"d": errors.New("db down")},
	}
	blobs := memstore.New()
	ctx := context.Background()
	for _, k := range []string{
		npmpackage.TarballKey("r1", "left-pad", "1.0.0"),
		npmpackage.TarballKey("r1", "@acme/widget", "1.0.0"),
		npmpackage.TarballKey("r1", "gone", "1.0.0"),
		"r1/npm/left-pad/left-pad-1.0.1.tgz", // another version's tarball
	} {
		if _, err := blobs.Put(ctx, k, strings.NewReader("x")); err != nil {
			t.Fatal(err)
		}
	}
	rec := &recordingAudit{}
	job := &reaper.Job{
		Store:   store,
		Content: func(context.Context, string) (storage.Store, error) { return blobs, nil },
		Auditor: rec,
		Grace:   20 * time.Minute,
		Now:     func() time.Time { return now },
	}

	res, err := job.Run(ctx)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Stale != 4 || res.Reaped != 2 || res.Skipped != 1 || res.Failed != 1 {
		t.Fatalf("result = %+v", res)
	}
	if want := now.Add(-20 * time.Minute); !store.cutoff.Equal(want) {
		t.Fatalf("cutoff = %v, want now minus the grace period (%v)", store.cutoff, want)
	}
	has := func(key string) bool { ok, _ := blobs.Exists(ctx, key); return ok }
	if has(npmpackage.TarballKey("r1", "left-pad", "1.0.0")) || has(npmpackage.TarballKey("r1", "@acme/widget", "1.0.0")) {
		t.Error("a reaped claim's tarball survived")
	}
	if !has(npmpackage.TarballKey("r1", "gone", "1.0.0")) || !has("r1/npm/left-pad/left-pad-1.0.1.tgz") {
		t.Error("a tarball the job did not reap was deleted")
	}
	if len(rec.events) != 2 || rec.events[0].Action != audit.ActionHostedPendingReaped || rec.events[0].TenantID != "t1" ||
		!strings.Contains(rec.events[0].Detail, `name="left-pad"`) {
		t.Fatalf("audit events = %+v", rec.events)
	}
}

func TestJob_DefaultsGraceToFifteenMinutes(t *testing.T) {
	now := time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC)
	store := &fakeStore{}
	job := &reaper.Job{Store: store, Now: func() time.Time { return now }}
	if _, err := job.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if want := now.Add(-reaper.DefaultGrace); !store.cutoff.Equal(want) || reaper.DefaultGrace != 15*time.Minute {
		t.Fatalf("cutoff = %v, want %v", store.cutoff, want)
	}
}

// tenantOnly limits the job to one tenant's claims: the shared database may
// hold stale claims of other tenants that a test must not reap.
type tenantOnly struct {
	reaper.Store
	tenantID string
}

func (s tenantOnly) ListStalePending(ctx context.Context, cutoff time.Time, limit int) ([]npmpackage.PendingClaim, error) {
	all, err := s.Store.ListStalePending(ctx, cutoff, 100000)
	var mine []npmpackage.PendingClaim
	for _, c := range all {
		if c.TenantID == s.tenantID {
			mine = append(mine, c)
		}
	}
	return mine, err
}

// Against Postgres: a publish that failed after writing its tarball leaves a
// pending claim. A run inside the grace period touches nothing; a later run
// deletes the claim and its tarball, never a ready or removed version's
// tarball, and the version can be published again.
func TestJob_Run_Postgres(t *testing.T) {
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
		t.Fatal(err)
	}
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", "npm-reaper-"+strconv.FormatInt(time.Now().UnixNano(), 36))
	if err != nil {
		t.Fatal(err)
	}
	reg, err := registriespg.New(database, "").Create(ctx, registries.Registry{
		TenantID: tenant.ID, Ecosystem: registries.NPM, Kind: registries.KindHosted, Slug: "reaper-" + strconv.FormatInt(time.Now().UnixNano(), 36), DisplayName: "r",
	})
	if err != nil {
		t.Fatal(err)
	}
	store := npmpackagepg.New(database)
	scoped := tenantOnly{Store: store, tenantID: tenant.ID}
	blobs := memstore.New()

	version := func(v string) npmpackage.Version {
		key, _ := tombstones.CanonicalVersion(registries.NPM, v)
		return npmpackage.Version{Version: v, VersionKey: key, Manifest: map[string]any{}, ContentDigest: "d", Shasum: "s", Integrity: "i", SizeBytes: 1}
	}
	writeBlob := func(v string) func(context.Context) error {
		return func(ctx context.Context) error {
			_, err := blobs.Put(ctx, npmpackage.TarballKey(reg.ID, "left-pad", v), strings.NewReader("tarball "+v))
			return err
		}
	}
	for _, v := range []string{"1.0.0", "1.1.0"} {
		if _, _, err := store.PublishVersion(ctx, tenant.ID, reg.ID, "left-pad", version(v), map[string]string{"latest": v}, writeBlob(v)); err != nil {
			t.Fatalf("publish %s: %v", v, err)
		}
	}
	// 1.1.0 is removed (its tarball stays), then a publish of 1.2.0 whose
	// tag target vanishes after the tarball is written leaves a claim.
	if _, _, err := store.RemoveVersion(ctx, tenant.ID, reg.ID, "left-pad", "1.1.0", npmpackage.Removal{}); err != nil {
		t.Fatal(err)
	}
	_, _, err = store.PublishVersion(ctx, tenant.ID, reg.ID, "left-pad", version("1.2.0"), map[string]string{"beta": "1.0.0"}, func(ctx context.Context) error {
		if err := writeBlob("1.2.0")(ctx); err != nil {
			return err
		}
		_, _, err := store.RemoveVersion(ctx, tenant.ID, reg.ID, "left-pad", "1.0.0", npmpackage.Removal{})
		return err
	})
	if !errors.Is(err, npmpackage.ErrInvalidDistTag) {
		t.Fatalf("publish err = %v, want ErrInvalidDistTag", err)
	}

	has := func(v string) bool {
		ok, _ := blobs.Exists(ctx, npmpackage.TarballKey(reg.ID, "left-pad", v))
		return ok
	}
	content := func(context.Context, string) (storage.Store, error) { return blobs, nil }
	now := time.Now()

	// Within the grace period: nothing is reaped.
	fresh := &reaper.Job{Store: scoped, Content: content, Grace: 15 * time.Minute, BatchSize: 1000}
	res, err := fresh.Run(ctx)
	if err != nil || res.Reaped != 0 {
		t.Fatalf("run within the grace period = %+v, %v", res, err)
	}
	if !has("1.2.0") {
		t.Fatal("a fresh claim's tarball was deleted")
	}

	// Past it: only the claim goes, with its tarball.
	later := &reaper.Job{Store: scoped, Content: content, Grace: 15 * time.Minute, BatchSize: 1000, Now: func() time.Time { return now.Add(time.Hour) }}
	res, err = later.Run(ctx)
	if err != nil || res.Reaped < 1 {
		t.Fatalf("run past the grace period = %+v, %v", res, err)
	}
	if has("1.2.0") {
		t.Fatal("the stale claim's tarball survived")
	}
	if !has("1.0.0") || !has("1.1.0") {
		t.Fatal("a removed version's tarball was deleted by the reaper")
	}
	if _, _, err := store.PublishVersion(ctx, tenant.ID, reg.ID, "left-pad", version("1.2.0"), nil, writeBlob("1.2.0")); err != nil {
		t.Fatalf("publish after the reap: %v", err)
	}
	// And the ready version stays: a later run finds nothing of it.
	res, err = later.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !has("1.2.0") {
		t.Fatalf("a ready version's tarball was deleted (run = %+v)", res)
	}
}
