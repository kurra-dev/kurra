package reaper_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/rubygemspackage"
	rubygemspackagepg "github.com/kurra-dev/kurra/internal/rubygemspackage/postgres"
	"github.com/kurra-dev/kurra/internal/rubygemspackage/reaper"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

type fakeStore struct {
	claims  []rubygemspackage.PendingClaim
	cutoff  time.Time
	reapOK  map[string]bool
	reapErr map[string]error
	keys    []string
}

func (f *fakeStore) ListStalePending(_ context.Context, cutoff time.Time, _ int) ([]rubygemspackage.PendingClaim, error) {
	f.cutoff = cutoff
	return f.claims, nil
}

func (f *fakeStore) ReapPending(ctx context.Context, c rubygemspackage.PendingClaim, _ time.Time, deleteBlobs func(context.Context, []string) error) (bool, error) {
	if err := f.reapErr[c.ID]; err != nil {
		return false, err
	}
	if !f.reapOK[c.ID] {
		return false, nil
	}
	return true, deleteBlobs(ctx, f.keys)
}

type recordingAudit struct{ events []audit.Event }

func (r *recordingAudit) Record(_ context.Context, e audit.Event) error {
	r.events = append(r.events, e)
	return nil
}

// The job asks for claims older than the grace period, deletes the objects
// the store names for the ones it reaps, audits each, and counts the skipped
// and failed ones without stopping.
func TestJob_Run(t *testing.T) {
	now := time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC)
	claim := func(id, name string) rubygemspackage.PendingClaim {
		return rubygemspackage.PendingClaim{ID: id, TenantID: "t1", RegistryID: "r1", Name: name, Version: "1.0.0", Platform: "java", Digest: "x", Since: now.Add(-time.Hour)}
	}
	store := &fakeStore{
		claims:  []rubygemspackage.PendingClaim{claim("a", "demo"), claim("b", "other"), claim("c", "gone"), claim("d", "broken")},
		reapOK:  map[string]bool{"a": true, "b": true},
		reapErr: map[string]error{"d": errors.New("db down")},
		keys:    []string{rubygemspackage.BlobKey("r1", "own")},
	}
	blobs := memstore.New()
	ctx := context.Background()
	for _, k := range []string{rubygemspackage.BlobKey("r1", "own"), rubygemspackage.BlobKey("r1", "other")} {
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
	if has(rubygemspackage.BlobKey("r1", "own")) || !has(rubygemspackage.BlobKey("r1", "other")) {
		t.Error("the job deleted something other than the objects the store named")
	}
	if len(rec.events) != 2 || rec.events[0].Action != audit.ActionHostedPendingReaped || rec.events[0].TenantID != "t1" ||
		!strings.Contains(rec.events[0].Detail, `name="demo"`) || !strings.Contains(rec.events[0].Detail, "ecosystem=rubygems") ||
		!strings.Contains(rec.events[0].Detail, `platform="java"`) {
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

func (s tenantOnly) ListStalePending(ctx context.Context, cutoff time.Time, _ int) ([]rubygemspackage.PendingClaim, error) {
	all, err := s.Store.ListStalePending(ctx, cutoff, 100000)
	var mine []rubygemspackage.PendingClaim
	for _, c := range all {
		if c.TenantID == s.tenantID {
			mine = append(mine, c)
		}
	}
	return mine, err
}

// Against Postgres: a push that died after writing its content leaves a
// pending claim. A run inside the grace period touches nothing; a later run
// deletes the claim and the object only it used, never the content of a ready
// or removed version, and the version can be pushed again.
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
	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", "rubygems-reaper-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := registriespg.New(database, "").Create(ctx, registries.Registry{
		TenantID: tenant.ID, Ecosystem: registries.RubyGems, Kind: registries.KindHosted, Slug: "reaper-" + suffix, DisplayName: "r",
	})
	if err != nil {
		t.Fatal(err)
	}
	store := rubygemspackagepg.New(database)
	scoped := tenantOnly{Store: store, tenantID: tenant.ID}
	blobs := memstore.New()

	version := func(v, digest string) rubygemspackage.Version {
		key, err := rubygemspackage.ParseVersion(v, "ruby")
		if err != nil {
			t.Fatal(err)
		}
		return rubygemspackage.Version{Version: v, Platform: "ruby", VersionKey: key, ContentDigest: digest, SizeBytes: 1}
	}
	writeBlob := func(digest string) func(context.Context) error {
		return func(ctx context.Context) error {
			_, err := blobs.Put(ctx, rubygemspackage.BlobKey(reg.ID, digest), strings.NewReader("content "+digest))
			return err
		}
	}
	has := func(digest string) bool {
		ok, _ := blobs.Exists(ctx, rubygemspackage.BlobKey(reg.ID, digest))
		return ok
	}
	// A ready version, a removed one, and the bytes the dying push used.
	for _, v := range []rubygemspackage.Version{version("1.0.0", "ready"), version("2.0.0", "removed")} {
		if _, _, err := store.PublishVersion(ctx, tenant.ID, reg.ID, "demo", v, writeBlob(v.ContentDigest)); err != nil {
			t.Fatalf("PublishVersion %s: %v", v.Version, err)
		}
	}
	if _, _, err := store.RemoveVersion(ctx, tenant.ID, reg.ID, "demo", "2.0.0", "", "admin", ""); err != nil {
		t.Fatal(err)
	}
	// The dying push: it wrote its content and crashed before finishing.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer func() { _ = recover() }()
		_, _, _ = store.PublishVersion(ctx, tenant.ID, reg.ID, "demo", version("3.0.0", "dying"), func(ctx context.Context) error {
			if err := writeBlob("dying")(ctx); err != nil {
				return err
			}
			panic("crashed")
		})
	}()
	wg.Wait()
	if !has("dying") {
		t.Fatal("the dying push wrote nothing")
	}
	content := func(context.Context, string) (storage.Store, error) { return blobs, nil }
	now := time.Now()

	// Within the grace period: nothing is reaped.
	fresh := &reaper.Job{Store: scoped, Content: content, Grace: 15 * time.Minute, BatchSize: 1000}
	res, err := fresh.Run(ctx)
	if err != nil || res.Reaped != 0 {
		t.Fatalf("run within the grace period = %+v, %v", res, err)
	}
	if !has("dying") {
		t.Fatal("a fresh claim's content was deleted")
	}

	// Past it: only the claim goes, with the object only it used.
	later := &reaper.Job{Store: scoped, Content: content, Grace: 15 * time.Minute, BatchSize: 1000, Now: func() time.Time { return now.Add(time.Hour) }}
	res, err = later.Run(ctx)
	if err != nil || res.Reaped != 1 {
		t.Fatalf("run past the grace period = %+v, %v", res, err)
	}
	if has("dying") {
		t.Fatal("the stale claim's content survived")
	}
	if !has("ready") || !has("removed") {
		t.Fatal("the reaper deleted the content of a ready or removed version")
	}
	if _, _, err := store.PublishVersion(ctx, tenant.ID, reg.ID, "demo", version("3.0.0", "dying"), writeBlob("dying")); err != nil {
		t.Fatalf("push after the reap: %v", err)
	}
	// And the finished push stays: another run finds nothing of it.
	res, err = later.Run(ctx)
	if err != nil || res.Reaped != 0 || !has("dying") {
		t.Fatalf("run after the retry = %+v, %v, content present: %v", res, err, has("dying"))
	}
	for _, f := range []string{"demo-1.0.0.gem", "demo-3.0.0.gem"} {
		if _, err := store.GetByFilename(ctx, tenant.ID, reg.ID, f); err != nil {
			t.Fatalf("ready version %s: %v", f, err)
		}
	}
	if _, err := store.GetByFilename(ctx, tenant.ID, reg.ID, "demo-2.0.0.gem"); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Fatalf("removed version: err = %v, want ErrNotFound", err)
	}
}
