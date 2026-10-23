package postgres_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/aptpackage"
	aptpackagepg "github.com/kurra-dev/kurra/internal/aptpackage/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	"github.com/kurra-dev/kurra/internal/tombstones"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

type fixture struct {
	store    *aptpackagepg.Store
	database *bun.DB
	tenant   string
	// registry and second are two hosted apt registries of the tenant; other
	// is a registry of another tenant.
	registry, second, other string
	otherTenant             string
}

// setup creates a fresh tenant with two hosted apt registries and a second
// tenant with one. KURRA_TEST_DATABASE_URL unset self-skips.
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
	tenants := tenancypg.New(database, rbacpg.New(database))
	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenants.CreateTenant(ctx, organization.ID, "Acme", "apt-pkg-"+suffix)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	other, err := tenants.CreateTenant(ctx, organization.ID, "Other", "apt-pkg-other-"+suffix)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	regs := registriespg.New(database, "")
	off := false
	create := func(tenantID, slug string) string {
		r, err := regs.Create(ctx, registries.Registry{TenantID: tenantID, Ecosystem: ecosystem.Apt, Kind: registries.KindHosted, Slug: slug, DisplayName: slug, StrictMode: &off})
		if err != nil {
			t.Fatalf("create registry %s: %v", slug, err)
		}
		return r.ID
	}
	return fixture{
		store: aptpackagepg.New(database), database: database, tenant: tenant.ID,
		registry: create(tenant.ID, "one"), second: create(tenant.ID, "two"),
		other: create(other.ID, "one"), otherTenant: other.ID,
	}
}

func pkg(t *testing.T, name, version, arch string) aptpackage.Package {
	t.Helper()
	key, err := aptpackage.VersionKey(version, arch)
	if err != nil {
		t.Fatal(err)
	}
	fileVersion := version
	for i, c := range version {
		if c == ':' {
			fileVersion = version[i+1:]
		}
	}
	return aptpackage.Package{
		Name: name, Version: version, FileVersion: fileVersion, Arch: arch, VersionKey: key, Source: name,
		Control: "Package: " + name + "\nVersion: " + version + "\nArchitecture: " + arch + "\n",
		SHA256:  "sha256-" + name + version + arch, SHA512: "sha512", MD5: "md5", SizeBytes: 10, PublishedBy: "user-1",
	}
}

func publish(t *testing.T, f fixture, registry, suite, component string, p aptpackage.Package) (aptpackage.Package, []string) {
	t.Helper()
	got, superseded, err := f.store.PublishPackage(context.Background(), f.tenant, registry, suite, component, p)
	if err != nil {
		t.Fatalf("publish %s %s in %s: %v", p.Name, p.Version, suite, err)
	}
	return got, superseded
}

func names(listed []aptpackage.Listed) []string {
	var out []string
	for _, l := range listed {
		out = append(out, l.Name+"="+l.Version+"@"+l.Component)
	}
	return out
}

func TestPublishPackage_RoundTripsAndListsInTheSuite(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	want := pkg(t, "tool", "1.0-1", "amd64")
	got, superseded := publish(t, f, f.registry, "stable", "main", want)
	if got.ID == "" || len(superseded) != 0 {
		t.Fatalf("published = %+v superseded %v", got, superseded)
	}
	read, err := f.store.GetPackage(ctx, f.tenant, f.registry, "tool", "1.0-1", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if read.Control != want.Control || read.SHA256 != want.SHA256 || read.SizeBytes != 10 || read.PublishedBy != "user-1" || read.CreatedAt.IsZero() {
		t.Fatalf("read = %+v", read)
	}
	if read.FileName() != "tool_1.0-1_amd64.deb" || read.PoolPath() != "pool/t/tool/tool_1.0-1_amd64.deb" {
		t.Errorf("FileName/PoolPath = %q %q", read.FileName(), read.PoolPath())
	}
	listed, err := f.store.ListListed(ctx, f.tenant, f.registry, "stable")
	if err != nil || len(listed) != 1 || listed[0].Component != "main" || listed[0].Name != "tool" {
		t.Fatalf("listed = %+v, %v", listed, err)
	}
	suites, err := f.store.ListSuites(ctx, f.tenant, f.registry)
	if err != nil || len(suites) != 1 || suites[0].Name != "stable" || suites[0].Generation != 1 {
		t.Fatalf("suites = %+v, %v", suites, err)
	}
}

func TestPublishPackage_NewerVersionSupersedesTheListingAndKeepsTheFile(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	publish(t, f, f.registry, "stable", "main", pkg(t, "tool", "1.0-1", "amd64"))
	publish(t, f, f.registry, "stable", "main", pkg(t, "tool", "1.0-1", "arm64"))
	_, superseded := publish(t, f, f.registry, "stable", "main", pkg(t, "tool", "1.1-1", "amd64"))
	if len(superseded) != 1 || superseded[0] != "1.0-1" {
		t.Fatalf("superseded = %v", superseded)
	}

	listed, err := f.store.ListListed(ctx, f.tenant, f.registry, "stable")
	if err != nil {
		t.Fatal(err)
	}
	got := names(listed)
	want := []string{"tool=1.1-1@main", "tool=1.0-1@main"} // amd64 then arm64
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("listed = %v, want %v", got, want)
	}
	// The superseded version is not a removal: its file is still served, its
	// name and version are not tombstoned and the suite counted three changes.
	if _, err := f.store.GetPackage(ctx, f.tenant, f.registry, "tool", "1.0-1", "amd64"); err != nil {
		t.Fatalf("superseded package not found: %v", err)
	}
	tombs := tombstonespg.New(f.database)
	if is, err := tombs.IsTombstoned(ctx, f.tenant, f.registry, ecosystem.Apt, "tool", "1.0-1/amd64"); err != nil || is {
		t.Fatalf("tombstoned = %v, %v", is, err)
	}
	if s, _ := f.store.GetSuite(ctx, f.tenant, f.registry, "stable"); s.Generation != 3 {
		t.Fatalf("generation = %d, want 3", s.Generation)
	}
	// An older version cannot be listed again, nor the same one.
	for _, v := range []string{"1.0-1", "1.0-2", "1.1-1"} {
		_, _, err := f.store.PublishPackage(ctx, f.tenant, f.registry, "stable", "main", pkg(t, "tool", v, "amd64"))
		var newer *aptpackage.NewerListedError
		if v == "1.1-1" {
			if !errors.Is(err, aptpackage.ErrPackageExists) {
				t.Fatalf("publish of the listed version = %v, want ErrPackageExists", err)
			}
			continue
		}
		if !errors.Is(err, aptpackage.ErrNewerListed) || !errors.As(err, &newer) || newer.Version != "1.1-1" {
			t.Fatalf("publish of %s = %v, want ErrNewerListed naming 1.1-1", v, err)
		}
	}
}

func TestPublishPackage_UsesDebianOrderingForSupersede(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	publish(t, f, f.registry, "stable", "main", pkg(t, "tool", "1.0~rc1-1", "all"))
	// 1.0 is newer than 1.0~rc1; 1:0.1 is newer than both.
	if _, sup := publish(t, f, f.registry, "stable", "main", pkg(t, "tool", "1.0-1", "all")); len(sup) != 1 {
		t.Fatalf("1.0-1 superseded %v", sup)
	}
	if _, sup := publish(t, f, f.registry, "stable", "main", pkg(t, "tool", "1:0.1-1", "all")); len(sup) != 1 || sup[0] != "1.0-1" {
		t.Fatalf("1:0.1-1 superseded %v", sup)
	}
	listed, _ := f.store.ListListed(ctx, f.tenant, f.registry, "stable")
	if len(listed) != 1 || listed[0].Version != "1:0.1-1" {
		t.Fatalf("listed = %v", names(listed))
	}
}

func TestPublishPackage_OtherSuiteIsIndependentAndSameContentIsAPromotion(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	p := pkg(t, "tool", "1.0-1", "amd64")
	first, _ := publish(t, f, f.registry, "testing", "main", p)
	// The same package, same bytes, into another suite is a promotion: the
	// package row is shared.
	second, _ := publish(t, f, f.registry, "stable", "contrib", p)
	if first.ID != second.ID {
		t.Fatalf("promotion made a second package row: %s != %s", first.ID, second.ID)
	}
	// The newer version in testing does not touch stable.
	publish(t, f, f.registry, "testing", "main", pkg(t, "tool", "2.0-1", "amd64"))
	stable, _ := f.store.ListListed(ctx, f.tenant, f.registry, "stable")
	if len(stable) != 1 || stable[0].Version != "1.0-1" || stable[0].Component != "contrib" {
		t.Fatalf("stable = %v", names(stable))
	}
	// A package listed twice in the same suite, even in another component.
	if _, _, err := f.store.PublishPackage(ctx, f.tenant, f.registry, "stable", "main", p); !errors.Is(err, aptpackage.ErrPackageExists) {
		t.Fatalf("second listing in one suite = %v, want ErrPackageExists", err)
	}
	// The same name and version with other bytes is refused.
	other := pkg(t, "tool", "1.0-1", "amd64")
	other.SHA256 = "different"
	if _, _, err := f.store.PublishPackage(ctx, f.tenant, f.registry, "beta", "main", other); !errors.Is(err, aptpackage.ErrPackageExists) {
		t.Fatalf("other content = %v, want ErrPackageExists", err)
	}
	// Nothing of the refused calls stays: no beta suite, no changed row.
	if _, err := f.store.GetSuite(ctx, f.tenant, f.registry, "beta"); !errors.Is(err, aptpackage.ErrNotFound) {
		t.Fatalf("beta suite = %v, want ErrNotFound", err)
	}
	if got, _ := f.store.GetPackage(ctx, f.tenant, f.registry, "tool", "1.0-1", "amd64"); got.SHA256 != p.SHA256 {
		t.Fatalf("the stored package changed: %+v", got)
	}
}

func TestPublishPackage_EpochOnlyDifferenceSharesAFileName(t *testing.T) {
	f := setup(t)
	publish(t, f, f.registry, "stable", "main", pkg(t, "tool", "1.0-1", "amd64"))
	other := pkg(t, "tool", "1:1.0-1", "amd64")
	if _, _, err := f.store.PublishPackage(context.Background(), f.tenant, f.registry, "stable", "main", other); !errors.Is(err, aptpackage.ErrPackageExists) {
		t.Fatalf("epoch-only variant = %v, want ErrPackageExists", err)
	}
}

func TestPublishPackage_TombstonedPackageIsRefused(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	tombs := tombstonespg.New(f.database)
	if _, _, err := tombs.Add(ctx, f.tenant, f.registry, ecosystem.Apt, "tool", "1.0-1/amd64", tombstones.KindRemoved, "test", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.PublishPackage(ctx, f.tenant, f.registry, "stable", "main", pkg(t, "tool", "1.0-1", "amd64")); !errors.Is(err, aptpackage.ErrPackageRemoved) {
		t.Fatalf("publish of a tombstoned package = %v, want ErrPackageRemoved", err)
	}
	// The tombstone is per registry.
	if _, _, err := f.store.PublishPackage(ctx, f.tenant, f.second, "stable", "main", pkg(t, "tool", "1.0-1", "amd64")); err != nil {
		t.Fatalf("publish in another registry: %v", err)
	}
}

func TestPackages_AreScopedByRegistryAndTenant(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	publish(t, f, f.registry, "stable", "main", pkg(t, "tool", "1.0-1", "amd64"))
	if _, err := f.store.GetPackage(ctx, f.tenant, f.second, "tool", "1.0-1", "amd64"); !errors.Is(err, aptpackage.ErrNotFound) {
		t.Errorf("same tenant, other registry = %v, want ErrNotFound", err)
	}
	if _, err := f.store.GetPackage(ctx, f.otherTenant, f.registry, "tool", "1.0-1", "amd64"); !errors.Is(err, aptpackage.ErrNotFound) {
		t.Errorf("other tenant, same registry id = %v, want ErrNotFound", err)
	}
	if l, _ := f.store.ListListed(ctx, f.otherTenant, f.registry, "stable"); len(l) != 0 {
		t.Errorf("other tenant lists %v", names(l))
	}
	if s, _ := f.store.ListSuites(ctx, f.otherTenant, f.registry); len(s) != 0 {
		t.Errorf("other tenant lists suites %v", s)
	}
	// The same package is independent in two hosted registries.
	publish(t, f, f.second, "stable", "main", pkg(t, "tool", "1.0-1", "amd64"))
	if l, _ := f.store.ListListed(ctx, f.tenant, f.second, "stable"); len(l) != 1 {
		t.Errorf("second registry lists %v", names(l))
	}
}

func TestPublishPackage_ConcurrentUploadsOfOnePackageCreateOneListing(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	var ok, exists atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := f.store.PublishPackage(ctx, f.tenant, f.registry, "stable", "main", pkg(t, "tool", "1.0-1", "amd64"))
			switch {
			case err == nil:
				ok.Add(1)
			case errors.Is(err, aptpackage.ErrPackageExists):
				exists.Add(1)
			default:
				t.Errorf("publish: %v", err)
			}
		}()
	}
	wg.Wait()
	if ok.Load() != 1 || exists.Load() != 7 {
		t.Fatalf("ok = %d, exists = %d, want 1 and 7", ok.Load(), exists.Load())
	}
	if s, _ := f.store.GetSuite(ctx, f.tenant, f.registry, "stable"); s.Generation != 1 {
		t.Fatalf("generation = %d, want 1", s.Generation)
	}
}

func TestPublishPackage_ConcurrentVersionsEndWithOneListed(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	versions := []string{"1.0-1", "1.1-1", "1.2-1", "1.3-1", "1.4-1", "1.5-1"}
	var wg sync.WaitGroup
	for _, v := range versions {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := f.store.PublishPackage(ctx, f.tenant, f.registry, "stable", "main", pkg(t, "tool", v, "amd64"))
			if err != nil && !errors.Is(err, aptpackage.ErrNewerListed) {
				t.Errorf("publish %s: %v", v, err)
			}
		}()
	}
	wg.Wait()
	listed, err := f.store.ListListed(ctx, f.tenant, f.registry, "stable")
	if err != nil || len(listed) != 1 || listed[0].Version != "1.5-1" {
		t.Fatalf("listed = %v, %v; want only 1.5-1", names(listed), err)
	}
}

func newSnapshot(generation int64, pending bool, date time.Time) aptpackage.NewSnapshot {
	return aptpackage.NewSnapshot{
		BuiltGeneration: generation, Pending: pending,
		Build: func(revision int64, notBefore time.Time) (aptpackage.Built, error) {
			d := date
			if !notBefore.IsZero() && !d.After(notBefore) {
				d = notBefore.Add(time.Second)
			}
			return aptpackage.Built{
				Release: []byte("Suite: stable\nRevision: " + strconv.FormatInt(revision, 10) + "\n"), Date: d,
				Files: []aptpackage.IndexFile{{Path: "main/binary-amd64/Packages", SHA256: "a", SHA512: "b", Size: 1}},
			}, nil
		},
	}
}

func TestSnapshots_ActiveReplacesActiveAndRevisionsGrow(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	publish(t, f, f.registry, "stable", "main", pkg(t, "tool", "1.0-1", "amd64"))
	now := time.Now().UTC().Truncate(time.Second)

	first, created, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, "stable", newSnapshot(1, false, now))
	if err != nil || !created {
		t.Fatalf("first snapshot = %v, %v", created, err)
	}
	if first.Revision != 1 || first.State != aptpackage.SnapshotActive || first.ActivatedAt == nil || first.ReleaseSHA256 == "" || len(first.Files) != 1 {
		t.Fatalf("first = %+v", first)
	}
	// A builder that read the same counter records nothing.
	if _, created, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, "stable", newSnapshot(1, false, now)); err != nil || created {
		t.Fatalf("duplicate build = %v, %v; want no snapshot", created, err)
	}

	publish(t, f, f.registry, "stable", "main", pkg(t, "tool", "1.1-1", "amd64"))
	// The date is not later than the previous one: the store hands the builder
	// the previous date so it can move on.
	second, created, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, "stable", newSnapshot(2, false, now))
	if err != nil || !created || second.Revision != 2 || !second.Date.After(first.Date) {
		t.Fatalf("second = %+v, %v, %v", second, created, err)
	}
	active, err := f.store.ActiveSnapshot(ctx, f.tenant, f.registry, "stable")
	if err != nil || active.Revision != 2 {
		t.Fatalf("active = %+v, %v", active, err)
	}
	recent, _ := f.store.RecentSnapshots(ctx, f.tenant, f.registry, "stable", 10)
	if len(recent) != 2 || recent[0].State != aptpackage.SnapshotActive || recent[1].State != aptpackage.SnapshotRetired || recent[1].ActivatedAt == nil {
		t.Fatalf("recent = %+v", recent)
	}
}

func TestSnapshots_PendingFlowAndStaleActivation(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	publish(t, f, f.registry, "stable", "main", pkg(t, "tool", "1.0-1", "amd64"))
	now := time.Now().UTC().Truncate(time.Second)

	one, _, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, "stable", newSnapshot(1, true, now))
	if err != nil || one.State != aptpackage.SnapshotPending || one.ActivatedAt != nil {
		t.Fatalf("pending = %+v, %v", one, err)
	}
	if _, err := f.store.ActiveSnapshot(ctx, f.tenant, f.registry, "stable"); !errors.Is(err, aptpackage.ErrNotFound) {
		t.Fatalf("active before a signature = %v, want ErrNotFound", err)
	}
	activated, err := f.store.ActivatePending(ctx, f.tenant, f.registry, "stable", one.Revision, []byte("gpg"), []byte("inrelease"), "FPR")
	if err != nil || activated.State != aptpackage.SnapshotActive || string(activated.ReleaseGPG) != "gpg" || string(activated.InRelease) != "inrelease" || activated.SignedBy != "FPR" {
		t.Fatalf("activated = %+v, %v", activated, err)
	}

	// A newer pending snapshot replaces an unsigned one; the active one keeps serving.
	publish(t, f, f.registry, "stable", "main", pkg(t, "tool", "1.1-1", "amd64"))
	two, _, _ := f.store.SaveSnapshot(ctx, f.tenant, f.registry, "stable", newSnapshot(2, true, now))
	publish(t, f, f.registry, "stable", "main", pkg(t, "tool", "1.2-1", "amd64"))
	three, _, _ := f.store.SaveSnapshot(ctx, f.tenant, f.registry, "stable", newSnapshot(3, true, now))
	if active, _ := f.store.ActiveSnapshot(ctx, f.tenant, f.registry, "stable"); active.Revision != one.Revision {
		t.Fatalf("active revision = %d, want %d", active.Revision, one.Revision)
	}
	if _, err := f.store.ActivatePending(ctx, f.tenant, f.registry, "stable", two.Revision, []byte("g"), nil, "F"); !errors.Is(err, aptpackage.ErrStalePending) {
		t.Fatalf("activating the replaced snapshot = %v, want ErrStalePending", err)
	}
	if p, _ := f.store.PendingSnapshot(ctx, f.tenant, f.registry, "stable"); p.Revision != three.Revision {
		t.Fatalf("pending revision = %d, want %d", p.Revision, three.Revision)
	}
	if _, err := f.store.ActivatePending(ctx, f.tenant, f.registry, "stable", three.Revision, nil, []byte("i"), "F"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.ActivatePending(ctx, f.tenant, f.registry, "stable", three.Revision, nil, []byte("i"), "F"); !errors.Is(err, aptpackage.ErrNoPending) {
		t.Fatalf("activating twice = %v, want ErrNoPending", err)
	}
	// A suite that does not exist has nothing pending, and nothing to build.
	if _, err := f.store.ActivatePending(ctx, f.tenant, f.registry, "ghost", 1, nil, nil, ""); !errors.Is(err, aptpackage.ErrNoPending) {
		t.Fatalf("ghost suite = %v, want ErrNoPending", err)
	}
	if _, _, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, "ghost", newSnapshot(1, false, now)); !errors.Is(err, aptpackage.ErrNotFound) {
		t.Fatalf("snapshot of a ghost suite = %v, want ErrNotFound", err)
	}
}

func TestSnapshots_RefreshIsRecordedOnceAndSuitesAreIndependent(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	publish(t, f, f.registry, "stable", "main", pkg(t, "tool", "1.0-1", "amd64"))
	publish(t, f, f.registry, "testing", "main", pkg(t, "tool", "1.0-1", "amd64"))
	now := time.Now().UTC().Truncate(time.Second)
	first, _, _ := f.store.SaveSnapshot(ctx, f.tenant, f.registry, "stable", newSnapshot(1, false, now))
	testing1, created, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, "testing", newSnapshot(1, false, now))
	if err != nil || !created || testing1.Revision != 1 {
		t.Fatalf("testing snapshot = %+v, %v, %v", testing1, created, err)
	}

	refresh := func() (aptpackage.Snapshot, bool) {
		ns := newSnapshot(1, false, now)
		ns.Refresh, ns.AfterRevision = true, first.Revision
		s, created, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, "stable", ns)
		if err != nil {
			t.Fatal(err)
		}
		return s, created
	}
	var wg sync.WaitGroup
	var made atomic.Int32
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, created := refresh(); created {
				made.Add(1)
			}
		}()
	}
	wg.Wait()
	if made.Load() != 1 {
		t.Fatalf("%d refreshes were recorded, want 1", made.Load())
	}
	latest, err := f.store.LatestSnapshot(ctx, f.tenant, f.registry, "stable")
	if err != nil || latest.Revision != 2 || latest.BuiltGeneration != 1 || !latest.Date.After(first.Date) {
		t.Fatalf("latest = %+v, %v", latest, err)
	}
	// The other suite's snapshots are untouched.
	if other, _ := f.store.LatestSnapshot(ctx, f.tenant, f.registry, "testing"); other.Revision != 1 {
		t.Fatalf("testing latest revision = %d", other.Revision)
	}
}

func TestSnapshots_ConcurrentBuildersRecordOneSnapshotPerGeneration(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	publish(t, f, f.registry, "stable", "main", pkg(t, "tool", "1.0-1", "amd64"))
	now := time.Now().UTC().Truncate(time.Second)
	var made atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, created, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, "stable", newSnapshot(1, false, now)); err != nil {
				t.Errorf("SaveSnapshot: %v", err)
			} else if created {
				made.Add(1)
			}
		}()
	}
	wg.Wait()
	if made.Load() != 1 {
		t.Fatalf("%d snapshots were recorded, want 1", made.Load())
	}
}

func TestSnapshots_AreScopedByTenant(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	publish(t, f, f.registry, "stable", "main", pkg(t, "tool", "1.0-1", "amd64"))
	f.store.SaveSnapshot(ctx, f.tenant, f.registry, "stable", newSnapshot(1, false, time.Now().UTC()))
	if _, err := f.store.ActiveSnapshot(ctx, f.otherTenant, f.registry, "stable"); !errors.Is(err, aptpackage.ErrNotFound) {
		t.Fatalf("other tenant sees the snapshot: %v", err)
	}
	if _, _, err := f.store.SaveSnapshot(ctx, f.otherTenant, f.registry, "stable", newSnapshot(5, false, time.Now().UTC())); !errors.Is(err, aptpackage.ErrNotFound) {
		t.Fatalf("other tenant snapshot = %v, want ErrNotFound", err)
	}
}

func TestDeleteRegistryRows_RemovesOnlyThatRegistry(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	publish(t, f, f.registry, "stable", "main", pkg(t, "tool", "1.0-1", "amd64"))
	publish(t, f, f.second, "stable", "main", pkg(t, "tool", "1.0-1", "amd64"))
	f.store.SaveSnapshot(ctx, f.tenant, f.registry, "stable", newSnapshot(1, false, time.Now().UTC()))
	if n, err := f.store.DeleteRegistryRows(ctx, f.tenant, f.registry); err != nil || n == 0 {
		t.Fatalf("delete = %d, %v", n, err)
	}
	if _, err := f.store.GetPackage(ctx, f.tenant, f.registry, "tool", "1.0-1", "amd64"); !errors.Is(err, aptpackage.ErrNotFound) {
		t.Fatalf("package after delete = %v", err)
	}
	if _, err := f.store.ActiveSnapshot(ctx, f.tenant, f.registry, "stable"); !errors.Is(err, aptpackage.ErrNotFound) {
		t.Fatalf("snapshot after delete = %v", err)
	}
	if _, err := f.store.GetPackage(ctx, f.tenant, f.second, "tool", "1.0-1", "amd64"); err != nil {
		t.Fatalf("second registry lost its package: %v", err)
	}
	if n, err := f.store.DeleteRegistryRows(ctx, f.tenant, f.registry); err != nil || n != 0 {
		t.Fatalf("second delete = %d, %v; want an idempotent no-op", n, err)
	}
	// Another tenant cannot delete this registry's rows.
	if n, _ := f.store.DeleteRegistryRows(ctx, f.otherTenant, f.second); n != 0 {
		t.Fatalf("other tenant deleted %d rows", n)
	}
}
