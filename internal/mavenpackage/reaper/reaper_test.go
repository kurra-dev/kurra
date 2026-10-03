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
	"github.com/kurra-dev/kurra/internal/mavenpackage"
	mavenpackagepg "github.com/kurra-dev/kurra/internal/mavenpackage/postgres"
	"github.com/kurra-dev/kurra/internal/mavenpackage/reaper"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

type fakeStore struct {
	claims  []mavenpackage.PendingClaim
	cutoff  time.Time
	reapOK  map[string]bool
	reapErr map[string]error
	keys    []string
}

func (f *fakeStore) ListStalePending(_ context.Context, cutoff time.Time, _ int) ([]mavenpackage.PendingClaim, error) {
	f.cutoff = cutoff
	return f.claims, nil
}

func (f *fakeStore) ReapPending(ctx context.Context, c mavenpackage.PendingClaim, _ time.Time, deleteBlobs mavenpackage.BlobDeleter) (bool, error) {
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
	claim := func(id, artifact string) mavenpackage.PendingClaim {
		return mavenpackage.PendingClaim{ID: id, TenantID: "t1", RegistryID: "r1", GroupID: "com.acme", ArtifactID: artifact,
			Version: "1.0.0", Path: "com/acme/" + artifact + "/1.0.0/" + artifact + "-1.0.0.jar", Digest: "x", Since: now.Add(-time.Hour)}
	}
	store := &fakeStore{
		claims:  []mavenpackage.PendingClaim{claim("a", "demo"), claim("b", "other"), claim("c", "gone"), claim("d", "broken")},
		reapOK:  map[string]bool{"a": true, "b": true},
		reapErr: map[string]error{"d": errors.New("db down")},
		keys:    []string{mavenpackage.BlobKey("r1", "own")},
	}
	blobs := memstore.New()
	ctx := context.Background()
	for _, k := range []string{mavenpackage.BlobKey("r1", "own"), mavenpackage.BlobKey("r1", "other")} {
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
	if has(mavenpackage.BlobKey("r1", "own")) || !has(mavenpackage.BlobKey("r1", "other")) {
		t.Error("the job deleted something other than the objects the store named")
	}
	if len(rec.events) != 2 || rec.events[0].Action != audit.ActionHostedPendingReaped || rec.events[0].TenantID != "t1" ||
		!strings.Contains(rec.events[0].Detail, `package="com.acme:demo"`) || !strings.Contains(rec.events[0].Detail, "ecosystem=maven") ||
		!strings.Contains(rec.events[0].Detail, `version="1.0.0"`) {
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

func (s tenantOnly) ListStalePending(ctx context.Context, cutoff time.Time, _ int) ([]mavenpackage.PendingClaim, error) {
	all, err := s.Store.ListStalePending(ctx, cutoff, 100000)
	var mine []mavenpackage.PendingClaim
	for _, c := range all {
		if c.TenantID == s.tenantID {
			mine = append(mine, c)
		}
	}
	return mine, err
}

// Against Postgres: a deploy that died after writing a file's content leaves a
// pending claim. A run inside the grace period touches nothing; a later run
// deletes the claim and the object only it used, never the content of a ready
// or removed version, and the file can be deployed again.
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
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", "maven-reaper-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := registriespg.New(database, "").Create(ctx, registries.Registry{
		TenantID: tenant.ID, Ecosystem: registries.Maven, Kind: registries.KindHosted, Slug: "reaper-" + suffix, DisplayName: "r",
	})
	if err != nil {
		t.Fatal(err)
	}
	store := mavenpackagepg.New(database)
	scoped := tenantOnly{Store: store, tenantID: tenant.ID}
	blobs := memstore.New()

	request := func(version, digest string) mavenpackage.ClaimRequest {
		key, snapshot, err := mavenpackage.ParseVersion(version)
		if err != nil {
			t.Fatal(err)
		}
		return mavenpackage.ClaimRequest{
			GroupID: "com.acme", ArtifactID: "demo", Version: version, VersionKey: key, Snapshot: snapshot, Principal: "token:one",
			File: mavenpackage.File{
				Path: "com/acme/demo/" + version + "/demo-" + version + ".jar", Kind: mavenpackage.KindContent,
				ContentDigest: digest, SHA1: "s1", MD5: "m5", SHA512: "s5", SizeBytes: 1,
			},
			LeaseTTL: time.Hour, ClaimGrace: time.Hour,
		}
	}
	writeBlob := func(digest string) {
		if _, err := blobs.Put(ctx, mavenpackage.BlobKey(reg.ID, digest), strings.NewReader("content "+digest)); err != nil {
			t.Fatal(err)
		}
	}
	has := func(digest string) bool {
		ok, _ := blobs.Exists(ctx, mavenpackage.BlobKey(reg.ID, digest))
		return ok
	}
	for _, v := range []struct{ version, digest string }{{"1.0.0", "ready"}, {"2.0.0", "removed"}} {
		claim, err := store.ClaimFile(ctx, tenant.ID, reg.ID, request(v.version, v.digest))
		if err != nil {
			t.Fatal(err)
		}
		writeBlob(v.digest)
		if _, err := store.CompleteFile(ctx, claim, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := store.CommitVersions(ctx, tenant.ID, reg.ID, "com.acme", "demo", mavenpackage.CommitRequest{Principal: "token:one", Versions: []string{v.version}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.RemoveVersion(ctx, tenant.ID, reg.ID, "com.acme", "demo", "2.0.0", "admin", "", nil); err != nil {
		t.Fatal(err)
	}
	// The dying deploy: it claimed and wrote its content, then crashed.
	if _, err := store.ClaimFile(ctx, tenant.ID, reg.ID, request("3.0.0", "dying")); err != nil {
		t.Fatal(err)
	}
	writeBlob("dying")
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
	for _, d := range []string{"ready", "removed"} {
		if !has(d) {
			t.Fatalf("the reaper deleted the content %q of a ready or removed version", d)
		}
	}
	if _, err := store.GetVersion(ctx, tenant.ID, reg.ID, "com.acme", "demo", "3.0.0"); !errors.Is(err, mavenpackage.ErrNotFound) {
		t.Fatalf("the staged version of the reaped claim: %v", err)
	}
	// The file can be deployed again, and a finished deploy is left alone.
	claim, err := store.ClaimFile(ctx, tenant.ID, reg.ID, request("3.0.0", "dying"))
	if err != nil {
		t.Fatalf("deploy after the reap: %v", err)
	}
	writeBlob("dying")
	if _, err := store.CompleteFile(ctx, claim, nil); err != nil {
		t.Fatal(err)
	}
	res, err = later.Run(ctx)
	if err != nil || res.Reaped != 0 || !has("dying") {
		t.Fatalf("run after the retry = %+v, %v, content present: %v", res, err, has("dying"))
	}
	if v, err := store.GetVersion(ctx, tenant.ID, reg.ID, "com.acme", "demo", "1.0.0"); err != nil || v.State != mavenpackage.StateReady {
		t.Fatalf("ready version = %+v, %v", v, err)
	}
	if v, err := store.GetVersion(ctx, tenant.ID, reg.ID, "com.acme", "demo", "2.0.0"); err != nil || v.State != mavenpackage.StateRemoved {
		t.Fatalf("removed version = %+v, %v", v, err)
	}
}
