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

	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
	terraformpackagepg "github.com/kurra-dev/kurra/internal/terraformpackage/postgres"
	"github.com/kurra-dev/kurra/internal/terraformpackage/reaper"
)

type fakeStore struct {
	claims  []terraformpackage.PendingClaim
	cutoff  time.Time
	reapOK  map[string]bool
	reapErr map[string]error
	keys    []string
}

func (f *fakeStore) ListStalePending(_ context.Context, cutoff time.Time, _ int) ([]terraformpackage.PendingClaim, error) {
	f.cutoff = cutoff
	return f.claims, nil
}

func (f *fakeStore) ReapPending(ctx context.Context, c terraformpackage.PendingClaim, _ time.Time, deleteBlobs func(context.Context, []string) error) (bool, error) {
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

// The job asks every source for claims older than the grace period, deletes
// the objects the store names for the ones it reaps, audits each with its
// kind, and counts the skipped and failed ones without stopping.
func TestJob_Run(t *testing.T) {
	now := time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC)
	claim := func(id, name string) terraformpackage.PendingClaim {
		return terraformpackage.PendingClaim{ID: id, TenantID: "t1", RegistryID: "r1", Name: name, Version: "1.0.0", Since: now.Add(-time.Hour)}
	}
	modules := &fakeStore{
		claims:  []terraformpackage.PendingClaim{claim("a", "acme/demo/aws"), claim("c", "acme/gone/aws"), claim("d", "acme/broken/aws")},
		reapOK:  map[string]bool{"a": true},
		reapErr: map[string]error{"d": errors.New("db down")},
		keys:    []string{terraformpackage.BlobKey("r1", "own")},
	}
	providers := &fakeStore{
		claims: []terraformpackage.PendingClaim{claim("p", "acme/random")},
		reapOK: map[string]bool{"p": true},
		keys:   []string{terraformpackage.BlobKey("r1", "zip")},
	}
	blobs := memstore.New()
	ctx := context.Background()
	for _, k := range []string{terraformpackage.BlobKey("r1", "own"), terraformpackage.BlobKey("r1", "zip"), terraformpackage.BlobKey("r1", "other")} {
		if _, err := blobs.Put(ctx, k, strings.NewReader("x")); err != nil {
			t.Fatal(err)
		}
	}
	rec := &recordingAudit{}
	job := &reaper.Job{
		Sources: []reaper.Source{{Kind: "module", Store: modules}, {Kind: "provider", Store: providers}},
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
	if want := now.Add(-20 * time.Minute); !modules.cutoff.Equal(want) || !providers.cutoff.Equal(want) {
		t.Fatalf("cutoffs = %v, %v; want now minus the grace period (%v)", modules.cutoff, providers.cutoff, want)
	}
	has := func(key string) bool { ok, _ := blobs.Exists(ctx, key); return ok }
	if has(terraformpackage.BlobKey("r1", "own")) || has(terraformpackage.BlobKey("r1", "zip")) || !has(terraformpackage.BlobKey("r1", "other")) {
		t.Error("the job deleted something other than the objects the stores named")
	}
	if len(rec.events) != 2 || rec.events[0].Action != audit.ActionHostedPendingReaped || rec.events[0].TenantID != "t1" ||
		!strings.Contains(rec.events[0].Detail, `name="acme/demo/aws"`) || !strings.Contains(rec.events[0].Detail, "ecosystem=terraform") ||
		!strings.Contains(rec.events[0].Detail, "kind=module") || !strings.Contains(rec.events[1].Detail, "kind=provider") {
		t.Fatalf("audit events = %+v", rec.events)
	}
}

func TestJob_DefaultsGraceToFifteenMinutes(t *testing.T) {
	now := time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC)
	store := &fakeStore{}
	job := &reaper.Job{Sources: []reaper.Source{{Kind: "module", Store: store}}, Now: func() time.Time { return now }}
	if _, err := job.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if want := now.Add(-reaper.DefaultGrace); !store.cutoff.Equal(want) || reaper.DefaultGrace != 15*time.Minute {
		t.Fatalf("cutoff = %v, want %v", store.cutoff, want)
	}
}

// tenantOnly limits a source to one tenant's claims: the shared database may
// hold stale claims of other tenants that a test must not reap.
type tenantOnly struct {
	reaper.Store
	tenantID string
}

func (s tenantOnly) ListStalePending(ctx context.Context, cutoff time.Time, _ int) ([]terraformpackage.PendingClaim, error) {
	all, err := s.Store.ListStalePending(ctx, cutoff, 100000)
	var mine []terraformpackage.PendingClaim
	for _, c := range all {
		if c.TenantID == s.tenantID {
			mine = append(mine, c)
		}
	}
	return mine, err
}

// Against Postgres: an upload that died after writing its objects leaves a
// pending claim. A run inside the grace period touches nothing; a later run
// deletes the claim and the objects only it used, never the content of a
// ready or removed version, and the version can be uploaded again. Modules and
// providers are both reaped.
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
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", "tf-reaper-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := registriespg.New(database, "tf.test").Create(ctx, registries.Registry{
		TenantID: tenant.ID, Ecosystem: registries.Terraform, Kind: registries.KindHosted, Slug: "reaper-" + suffix, DisplayName: "r",
	})
	if err != nil {
		t.Fatal(err)
	}
	modules, providers := terraformpackagepg.New(database), terraformpackagepg.NewProviders(database)
	blobs := memstore.New()
	put := func(digest string) error {
		_, err := blobs.Put(ctx, terraformpackage.BlobKey(reg.ID, digest), strings.NewReader("content "+digest))
		return err
	}
	has := func(digest string) bool {
		ok, _ := blobs.Exists(ctx, terraformpackage.BlobKey(reg.ID, digest))
		return ok
	}
	moduleVersion := func(v, digest string) terraformpackage.Version {
		key, err := terraformpackage.VersionKey(v)
		if err != nil {
			t.Fatal(err)
		}
		return terraformpackage.Version{Version: v, VersionKey: key, ContentDigest: digest, SizeBytes: 1}
	}
	providerVersion := func(v, prefix string) terraformpackage.ProviderVersion {
		key, err := terraformpackage.VersionKey(v)
		if err != nil {
			t.Fatal(err)
		}
		return terraformpackage.ProviderVersion{
			Version: v, VersionKey: key, Protocols: []string{"5.0"}, SigningKeyID: uuid.NewString(),
			ShasumsDigest: prefix + "-sums", ShasumsSize: 1, SignatureDigest: prefix + "-sig",
			Packages: []terraformpackage.ProviderPackage{{OS: "linux", Arch: "amd64", Filename: "p.zip", SHA256: prefix + "-zip", SizeBytes: 1}},
		}
	}
	writeAll := func(digests ...string) func(context.Context) error {
		return func(context.Context) error {
			for _, d := range digests {
				if err := put(d); err != nil {
					return err
				}
			}
			return nil
		}
	}

	for _, v := range []terraformpackage.Version{moduleVersion("1.0.0", "ready"), moduleVersion("2.0.0", "removed")} {
		if _, _, err := modules.PublishVersion(ctx, tenant.ID, reg.ID, "acme", "vpc", "aws", v, writeAll(v.ContentDigest)); err != nil {
			t.Fatalf("PublishVersion %s: %v", v.Version, err)
		}
	}
	if _, _, err := modules.RemoveVersion(ctx, tenant.ID, reg.ID, "acme", "vpc", "aws", "2.0.0", "admin", ""); err != nil {
		t.Fatal(err)
	}
	live := providerVersion("1.0.0", "live")
	if _, _, err := providers.PublishProviderVersion(ctx, tenant.ID, reg.ID, "acme", "random", live, writeAll("live-sums", "live-sig", "live-zip")); err != nil {
		t.Fatal(err)
	}

	// Two dying uploads: they wrote their objects and crashed before finishing.
	crash := func(f func()) {
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { _ = recover() }()
			f()
		}()
		wg.Wait()
	}
	crash(func() {
		_, _, _ = modules.PublishVersion(ctx, tenant.ID, reg.ID, "acme", "vpc", "aws", moduleVersion("3.0.0", "dying"), func(ctx context.Context) error {
			_ = put("dying")
			panic("crashed")
		})
	})
	dyingProvider := providerVersion("2.0.0", "dyingp")
	crash(func() {
		_, _, _ = providers.PublishProviderVersion(ctx, tenant.ID, reg.ID, "acme", "random", dyingProvider, func(ctx context.Context) error {
			_ = writeAll("dyingp-sums", "dyingp-sig", "dyingp-zip")(ctx)
			panic("crashed")
		})
	})
	if !has("dying") || !has("dyingp-zip") {
		t.Fatal("the dying uploads wrote nothing")
	}
	content := func(context.Context, string) (storage.Store, error) { return blobs, nil }
	sources := []reaper.Source{
		{Kind: "module", Store: tenantOnly{Store: modules, tenantID: tenant.ID}},
		{Kind: "provider", Store: tenantOnly{Store: providers, tenantID: tenant.ID}},
	}
	now := time.Now()

	fresh := &reaper.Job{Sources: sources, Content: content, Grace: 15 * time.Minute, BatchSize: 1000}
	res, err := fresh.Run(ctx)
	if err != nil || res.Reaped != 0 {
		t.Fatalf("run within the grace period = %+v, %v", res, err)
	}
	if !has("dying") || !has("dyingp-zip") {
		t.Fatal("a fresh claim's content was deleted")
	}

	later := &reaper.Job{Sources: sources, Content: content, Grace: 15 * time.Minute, BatchSize: 1000, Now: func() time.Time { return now.Add(time.Hour) }}
	res, err = later.Run(ctx)
	if err != nil || res.Reaped != 2 {
		t.Fatalf("run past the grace period = %+v, %v", res, err)
	}
	for _, d := range []string{"dying", "dyingp-sums", "dyingp-sig", "dyingp-zip"} {
		if has(d) {
			t.Fatalf("the stale claim's object %q survived", d)
		}
	}
	for _, d := range []string{"ready", "removed", "live-sums", "live-sig", "live-zip"} {
		if !has(d) {
			t.Fatalf("the reaper deleted the object %q of a ready or removed version", d)
		}
	}
	if _, _, err := modules.PublishVersion(ctx, tenant.ID, reg.ID, "acme", "vpc", "aws", moduleVersion("3.0.0", "dying"), writeAll("dying")); err != nil {
		t.Fatalf("upload after the reap: %v", err)
	}
	if _, _, err := providers.PublishProviderVersion(ctx, tenant.ID, reg.ID, "acme", "random", dyingProvider, writeAll("dyingp-sums", "dyingp-sig", "dyingp-zip")); err != nil {
		t.Fatalf("provider upload after the reap: %v", err)
	}
	res, err = later.Run(ctx)
	if err != nil || res.Reaped != 0 || !has("dying") {
		t.Fatalf("run after the retries = %+v, %v, content present: %v", res, err, has("dying"))
	}
	if _, err := modules.GetVersion(ctx, tenant.ID, reg.ID, "acme", "vpc", "aws", "2.0.0"); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Fatalf("removed version: err = %v, want ErrNotFound", err)
	}
}
