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
	"github.com/kurra-dev/kurra/internal/pypipackage"
	pypipackagepg "github.com/kurra-dev/kurra/internal/pypipackage/postgres"
	"github.com/kurra-dev/kurra/internal/pypipackage/reaper"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

type fakeStore struct {
	claims  []pypipackage.PendingClaim
	cutoff  time.Time
	reapOK  map[string]bool
	reapErr map[string]error
	keys    []string
}

func (f *fakeStore) ListStalePending(_ context.Context, cutoff time.Time, _ int) ([]pypipackage.PendingClaim, error) {
	f.cutoff = cutoff
	return f.claims, nil
}

func (f *fakeStore) ReapPending(ctx context.Context, c pypipackage.PendingClaim, _ time.Time, deleteBlobs func(context.Context, []string) error) (bool, error) {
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
	claim := func(id, filename string) pypipackage.PendingClaim {
		return pypipackage.PendingClaim{ID: id, TenantID: "t1", RegistryID: "r1", Name: "demo", Filename: filename, Version: "1.0.0", Since: now.Add(-time.Hour)}
	}
	store := &fakeStore{
		claims:  []pypipackage.PendingClaim{claim("a", "demo-1.0.0.tar.gz"), claim("b", "demo-1.0.0.whl"), claim("c", "gone"), claim("d", "broken")},
		reapOK:  map[string]bool{"a": true, "b": true},
		reapErr: map[string]error{"d": errors.New("db down")},
		keys:    []string{pypipackage.BlobKey("r1", "own")},
	}
	blobs := memstore.New()
	ctx := context.Background()
	for _, k := range []string{pypipackage.BlobKey("r1", "own"), pypipackage.BlobKey("r1", "other")} {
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
	if has(pypipackage.BlobKey("r1", "own")) || !has(pypipackage.BlobKey("r1", "other")) {
		t.Error("the job deleted something other than the objects the store named")
	}
	if len(rec.events) != 2 || rec.events[0].Action != audit.ActionHostedPendingReaped || rec.events[0].TenantID != "t1" ||
		!strings.Contains(rec.events[0].Detail, `filename="demo-1.0.0.tar.gz"`) {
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

func (s tenantOnly) ListStalePending(ctx context.Context, cutoff time.Time, _ int) ([]pypipackage.PendingClaim, error) {
	all, err := s.Store.ListStalePending(ctx, cutoff, 100000)
	var mine []pypipackage.PendingClaim
	for _, c := range all {
		if c.TenantID == s.tenantID {
			mine = append(mine, c)
		}
	}
	return mine, err
}

// Against Postgres: an upload that died after writing its content leaves a
// pending claim. A run inside the grace period touches nothing; a later run
// deletes the claim and the objects only it used, never the content of a
// ready or removed file, and the filename can be uploaded again.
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
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", "pypi-reaper-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := registriespg.New(database, "").Create(ctx, registries.Registry{
		TenantID: tenant.ID, Ecosystem: registries.PyPI, Kind: registries.KindHosted, Slug: "reaper-" + suffix, DisplayName: "r",
	})
	if err != nil {
		t.Fatal(err)
	}
	store := pypipackagepg.New(database)
	scoped := tenantOnly{Store: store, tenantID: tenant.ID}
	blobs := memstore.New()

	file := func(version, filename, sha string) pypipackage.File {
		key, _ := tombstones.CanonicalVersion(registries.PyPI, version)
		return pypipackage.File{
			Version: version, CanonicalVersion: key, Filename: filename, FileType: pypipackage.FileTypeSdist, PyVersion: "source",
			SHA256: sha, MD5: "m", Blake2b256: "b", SizeBytes: 1,
		}
	}
	writeBlob := func(sha string) func(context.Context) error {
		return func(ctx context.Context) error {
			_, err := blobs.Put(ctx, pypipackage.BlobKey(reg.ID, sha), strings.NewReader("content "+sha))
			return err
		}
	}
	has := func(sha string) bool {
		ok, _ := blobs.Exists(ctx, pypipackage.BlobKey(reg.ID, sha))
		return ok
	}
	// A ready file, a removed one, and the same bytes the dying upload used.
	for _, f := range []pypipackage.File{file("1.0.0", "demo-1.0.0.tar.gz", "ready"), file("2.0.0", "demo-2.0.0.tar.gz", "removed")} {
		if _, _, err := store.PutFile(ctx, tenant.ID, reg.ID, "demo", "demo", f, writeBlob(f.SHA256)); err != nil {
			t.Fatalf("PutFile %s: %v", f.Filename, err)
		}
	}
	if _, err := store.RemoveRelease(ctx, tenant.ID, reg.ID, "demo", "2.0.0", "admin", ""); err != nil {
		t.Fatal(err)
	}
	// The dying upload: it wrote its content and crashed before finishing.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer func() { _ = recover() }()
		_, _, _ = store.PutFile(ctx, tenant.ID, reg.ID, "demo", "demo", file("3.0.0", "demo-3.0.0.tar.gz", "dying"), func(ctx context.Context) error {
			if err := writeBlob("dying")(ctx); err != nil {
				return err
			}
			panic("crashed")
		})
	}()
	wg.Wait()
	if !has("dying") {
		t.Fatal("the dying upload wrote nothing")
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

	// Past it: only the claim goes, with the objects only it used.
	later := &reaper.Job{Store: scoped, Content: content, Grace: 15 * time.Minute, BatchSize: 1000, Now: func() time.Time { return now.Add(time.Hour) }}
	res, err = later.Run(ctx)
	if err != nil || res.Reaped != 1 {
		t.Fatalf("run past the grace period = %+v, %v", res, err)
	}
	if has("dying") {
		t.Fatal("the stale claim's content survived")
	}
	if !has("ready") || !has("removed") {
		t.Fatal("the reaper deleted the content of a ready or removed file")
	}
	if _, _, err := store.PutFile(ctx, tenant.ID, reg.ID, "demo", "demo", file("3.0.0", "demo-3.0.0.tar.gz", "dying"), writeBlob("dying")); err != nil {
		t.Fatalf("upload after the reap: %v", err)
	}
	// And the finished upload stays: another run finds nothing of it.
	res, err = later.Run(ctx)
	if err != nil || res.Reaped != 0 || !has("dying") {
		t.Fatalf("run after the retry = %+v, %v, content present: %v", res, err, has("dying"))
	}
	for _, name := range []string{"demo-1.0.0.tar.gz", "demo-3.0.0.tar.gz"} {
		if _, err := store.GetFile(ctx, tenant.ID, reg.ID, "demo", name); err != nil {
			t.Fatalf("ready file %s: %v", name, err)
		}
	}
}
