package reaper_test

import (
	"context"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/aptpackage"
	aptpackagepg "github.com/kurra-dev/kurra/internal/aptpackage/postgres"
	"github.com/kurra-dev/kurra/internal/aptpackage/reaper"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

type recordingAudit struct{ events []audit.Event }

func (r *recordingAudit) Record(_ context.Context, e audit.Event) error {
	r.events = append(r.events, e)
	return nil
}

// fakeStore lists one registry and treats every candidate digest as
// unreferenced, except the ones in keep.
type fakeStore struct {
	regs       []aptpackage.PoolRegistry
	keep       map[string]bool
	candidates []string
	failFor    map[string]error
}

func (f *fakeStore) ListPoolRegistries(_ context.Context, after string, _ int) ([]aptpackage.PoolRegistry, error) {
	var out []aptpackage.PoolRegistry
	for _, r := range f.regs {
		if r.RegistryID > after {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeStore) ReapPool(ctx context.Context, _, registryID string, digests []string, deleteBlobs func(context.Context, []string) error) (int, error) {
	if len(digests) == 0 {
		return 0, nil
	}
	if err := f.failFor[registryID]; err != nil {
		return 0, err
	}
	f.candidates = append(f.candidates, digests...)
	var keys []string
	for _, d := range digests {
		if !f.keep[d] {
			keys = append(keys, aptpackage.PoolKey(registryID, d))
		}
	}
	if len(keys) == 0 {
		return 0, nil
	}
	return len(keys), deleteBlobs(ctx, keys)
}

// The job offers the store only files older than the grace period, deletes
// what the store names, audits each registry it deleted from and carries on
// after a registry that fails.
func TestJob_Run(t *testing.T) {
	ctx := context.Background()
	blobs := memstore.New()
	put := func(registryID, digest string) {
		if _, err := blobs.Put(ctx, aptpackage.PoolKey(registryID, digest), strings.NewReader("x")); err != nil {
			t.Fatal(err)
		}
	}
	has := func(registryID, digest string) bool {
		ok, _ := blobs.Exists(ctx, aptpackage.PoolKey(registryID, digest))
		return ok
	}
	for _, d := range []string{"old", "kept"} {
		put("r1", d)
		put("r3", d)
	}
	// A key under another directory of the registry is not a pool file.
	if _, err := blobs.Put(ctx, aptpackage.IndexKey("r1", "index"), strings.NewReader("x")); err != nil {
		t.Fatal(err)
	}
	store := &fakeStore{
		regs:    []aptpackage.PoolRegistry{{TenantID: "t1", RegistryID: "r1"}, {TenantID: "t1", RegistryID: "r2"}, {TenantID: "t2", RegistryID: "r3"}},
		keep:    map[string]bool{"kept": true},
		failFor: map[string]error{},
	}
	rec := &recordingAudit{}
	job := &reaper.Job{
		Store:   store,
		Content: func(context.Context, string) (storage.Store, error) { return blobs, nil },
		Auditor: rec,
		Grace:   time.Hour,
	}

	// Within the grace period nothing is offered, so nothing is deleted.
	res, err := job.Run(ctx)
	if err != nil || res.Deleted != 0 || len(store.candidates) != 0 {
		t.Fatalf("run within the grace period = %+v, %v, candidates %v", res, err, store.candidates)
	}

	job.Now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	res, err = job.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.Registries != 3 || res.Deleted != 2 || res.Failed != 0 {
		t.Errorf("result = %+v, want 3 registries, 2 deleted (r2 holds no files)", res)
	}
	for _, r := range []string{"r1", "r3"} {
		if has(r, "old") || !has(r, "kept") {
			t.Errorf("%s: old present %v, kept present %v", r, has(r, "old"), has(r, "kept"))
		}
	}
	if ok, _ := blobs.Exists(ctx, aptpackage.IndexKey("r1", "index")); !ok {
		t.Error("an index file was offered to the cleanup")
	}
	slices.Sort(store.candidates)
	if want := []string{"kept", "kept", "old", "old"}; !slices.Equal(store.candidates, want) {
		t.Errorf("candidates = %v, want %v", store.candidates, want)
	}
	if len(rec.events) != 2 || rec.events[0].Action != audit.ActionHostedCleanup || rec.events[0].Actor != reaper.Actor ||
		rec.events[0].TenantID != "t1" || rec.events[0].Metadata["registry_id"] != "r1" ||
		rec.events[0].Metadata["ecosystem"] != "apt" || rec.events[0].Metadata["files"] != 1 {
		t.Errorf("audit events = %+v", rec.events)
	}

	// A failing registry is counted and does not stop the others.
	put("r1", "again")
	store.failFor = map[string]error{"r1": errors.New("db down")}
	res, err = job.Run(ctx)
	if err != nil || res.Failed != 1 || !has("r1", "again") {
		t.Errorf("run with a failing registry = %+v, %v, file kept %v", res, err, has("r1", "again"))
	}
}

// Against Postgres and the real store: a file written by an upload that never
// listed its package goes, and the files of published, removed and not yet
// purged packages stay.
func TestJob_RunAgainstPostgres(t *testing.T) {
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
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", "apt-reaper-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	off := false
	reg, err := registriespg.New(database, "").Create(ctx, registries.Registry{
		TenantID: tenant.ID, Ecosystem: ecosystem.Apt, Kind: registries.KindHosted, Slug: "reap", DisplayName: "reap", StrictMode: &off,
	})
	if err != nil {
		t.Fatal(err)
	}
	store := aptpackagepg.New(database)
	blobs := memstore.New()
	put := func(digest string) {
		if _, err := blobs.Put(ctx, aptpackage.PoolKey(reg.ID, digest), strings.NewReader("content "+digest)); err != nil {
			t.Fatal(err)
		}
	}
	has := func(digest string) bool {
		ok, _ := blobs.Exists(ctx, aptpackage.PoolKey(reg.ID, digest))
		return ok
	}
	publish := func(name string) aptpackage.Package {
		key, err := aptpackage.VersionKey("1.0", "amd64")
		if err != nil {
			t.Fatal(err)
		}
		p := aptpackage.Package{
			Name: name, Version: "1.0", FileVersion: "1.0", Arch: "amd64", VersionKey: key, Source: name,
			Control: "Package: " + name + "\n", SHA256: "sha-" + name, SHA512: "x", MD5: "x", SizeBytes: 1,
		}
		put(p.SHA256)
		got, _, err := store.PublishPackage(ctx, tenant.ID, reg.ID, "stable", "main", p)
		if err != nil {
			t.Fatalf("publish %s: %v", name, err)
		}
		return got
	}
	publish("ready")
	publish("removed")
	publish("purged")
	ref := func(name string) aptpackage.Ref { return aptpackage.Ref{Name: name, Version: "1.0", Arch: "amd64"} }
	for _, n := range []string{"removed", "purged"} {
		if _, err := store.RemovePackage(ctx, tenant.ID, reg.ID, ref(n), "admin", ""); err != nil {
			t.Fatal(err)
		}
	}
	// A purge whose delete failed leaves the file of a purged package.
	if _, err := store.PurgePackage(ctx, tenant.ID, reg.ID, ref("purged"), "admin", func(context.Context, []string) error { return errors.New("down") }); err == nil {
		t.Fatal("the failing delete was not reported")
	}
	// An upload that wrote its file and never listed the package.
	put("sha-orphan")

	only := scoped{Store: store, registry: reg.ID}
	content := func(context.Context, string) (storage.Store, error) { return blobs, nil }
	fresh := &reaper.Job{Store: only, Content: content, Grace: time.Hour}
	if res, err := fresh.Run(ctx); err != nil || res.Deleted != 0 || !has("sha-orphan") {
		t.Fatalf("run within the grace period = %+v, %v", res, err)
	}
	later := &reaper.Job{Store: only, Content: content, Grace: time.Hour, Now: func() time.Time { return time.Now().Add(2 * time.Hour) }}
	res, err := later.Run(ctx)
	if err != nil || res.Deleted != 2 {
		t.Fatalf("run past the grace period = %+v, %v", res, err)
	}
	if has("sha-orphan") || has("sha-purged") {
		t.Error("an unreferenced file survived")
	}
	for _, d := range []string{"sha-ready", "sha-removed"} {
		if !has(d) {
			t.Errorf("the file %s of a published or restorable package was deleted", d)
		}
	}
	if res, err := later.Run(ctx); err != nil || res.Deleted != 0 {
		t.Errorf("a second run = %+v, %v", res, err)
	}
}

// scoped narrows the store's registries to one, so the test never reaches
// another tenant's rows in a shared database.
type scoped struct {
	*aptpackagepg.Store
	registry string
}

func (s scoped) ListPoolRegistries(ctx context.Context, after string, limit int) ([]aptpackage.PoolRegistry, error) {
	all, err := s.Store.ListPoolRegistries(ctx, after, 100000)
	var out []aptpackage.PoolRegistry
	for _, r := range all {
		if r.RegistryID == s.registry && len(out) < limit {
			out = append(out, r)
		}
	}
	return out, err
}
