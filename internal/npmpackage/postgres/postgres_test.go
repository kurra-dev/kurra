package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/npmpackage"
	npmpackagepg "github.com/kurra-dev/kurra/internal/npmpackage/postgres"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

type env struct {
	store *npmpackagepg.Store
	regs  *registriespg.Store
	org   *orgpg.Store
	ten   *tenancypg.Store
	tomb  *tombstonespg.Store
}

// setup connects and migrates; KURRA_TEST_DATABASE_URL unset self-skips.
func setup(t *testing.T) env {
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
	return env{
		store: npmpackagepg.New(database),
		regs:  registriespg.New(database, ""),
		org:   orgpg.New(database),
		ten:   tenancypg.New(database, rbacpg.New(database)),
		tomb:  tombstonespg.New(database),
	}
}

func uniq(prefix string) string {
	return prefix + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}

func (e env) tenant(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	organization, err := e.org.CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := e.ten.CreateTenant(ctx, organization.ID, "Acme", uniq("npm-pkg"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	return tenant.ID
}

func (e env) hostedRegistry(t *testing.T, tenantID string) string {
	t.Helper()
	slug := uniq("hosted")
	r, err := e.regs.Create(context.Background(), registries.Registry{
		TenantID: tenantID, Ecosystem: ecosystem.NPM, Kind: registries.KindHosted, Slug: slug, DisplayName: slug,
	})
	if err != nil {
		t.Fatalf("create hosted registry: %v", err)
	}
	return r.ID
}

func testVersion(version string) npmpackage.Version {
	return npmpackage.Version{Version: version, VersionKey: version, Manifest: map[string]any{}, ContentDigest: "d", Shasum: "s", Integrity: "i", SizeBytes: 1}
}

var noop = func(context.Context) error { return nil }

// A failed store releases the claim with nothing committed, so a retry of
// the same version succeeds; a duplicate never calls store.
func TestStore_PublishVersion_StoreCallbackIsTheClaim(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	errWrite := errors.New("blob write failed")
	_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", testVersion("1.0.0"), nil, func(context.Context) error { return errWrite })
	if !errors.Is(err, errWrite) {
		t.Fatalf("PublishVersion with failing store: err = %v, want %v", err, errWrite)
	}
	if _, err := e.store.GetPackage(ctx, tenantID, registryID, "left-pad"); !errors.Is(err, npmpackage.ErrNotFound) {
		t.Fatalf("GetPackage after rolled-back publish: err = %v, want ErrNotFound", err)
	}

	calls := 0
	countingStore := func(context.Context) error { calls++; return nil }
	if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", testVersion("1.0.0"), nil, countingStore); err != nil {
		t.Fatalf("retry PublishVersion: %v", err)
	}
	if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", testVersion("1.0.0"), nil, countingStore); !errors.Is(err, npmpackage.ErrVersionExists) {
		t.Fatalf("duplicate PublishVersion: err = %v, want ErrVersionExists", err)
	}
	if calls != 1 {
		t.Fatalf("store calls = %d, want 1 (the duplicate must not reach store)", calls)
	}
}

// Two spellings of one version share a canonical key, so the second is a
// duplicate even though the strings differ.
func TestStore_PublishVersion_CanonicalKeyIsUnique(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	first := testVersion("1.0.0")
	if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", first, nil, noop); err != nil {
		t.Fatalf("PublishVersion: %v", err)
	}
	second := testVersion("v1.0.0")
	second.VersionKey = first.VersionKey
	if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", second, nil, noop); !errors.Is(err, npmpackage.ErrVersionExists) {
		t.Fatalf("PublishVersion of another spelling: err = %v, want ErrVersionExists", err)
	}
}

// The same package name in two registries of one tenant is two packages.
func TestStore_RegistriesAreIndependent(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	regA := e.hostedRegistry(t, tenantID)
	regB := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	if _, _, err := e.store.PublishVersion(ctx, tenantID, regA, "left-pad", testVersion("1.0.0"), nil, noop); err != nil {
		t.Fatalf("publish to A: %v", err)
	}
	if _, err := e.store.GetPackage(ctx, tenantID, regB, "left-pad"); !errors.Is(err, npmpackage.ErrNotFound) {
		t.Fatalf("GetPackage in B: err = %v, want ErrNotFound", err)
	}
	// The same version is free in B.
	if _, _, err := e.store.PublishVersion(ctx, tenantID, regB, "left-pad", testVersion("1.0.0"), nil, noop); err != nil {
		t.Fatalf("publish same name and version to B: %v", err)
	}
	if _, err := e.store.SetDistTag(ctx, tenantID, regA, "left-pad", "next", "1.0.0"); err != nil {
		t.Fatalf("SetDistTag in A: %v", err)
	}
	pkgB, err := e.store.GetPackage(ctx, tenantID, regB, "left-pad")
	if err != nil {
		t.Fatalf("GetPackage in B: %v", err)
	}
	if _, ok := pkgB.DistTags["next"]; ok {
		t.Fatalf("dist-tag written in A is visible in B: %v", pkgB.DistTags)
	}
	pkgA, err := e.store.GetPackage(ctx, tenantID, regA, "left-pad")
	if err != nil {
		t.Fatalf("GetPackage in A: %v", err)
	}
	if _, _, err := e.store.RemovePackage(ctx, tenantID, regA, "left-pad", npmpackage.Removal{Rev: pkgA.Rev}); err != nil {
		t.Fatalf("RemovePackage in A: %v", err)
	}
	if _, err := e.store.GetVersion(ctx, tenantID, regB, "left-pad", "1.0.0"); err != nil {
		t.Fatalf("version in B after removing A's: %v", err)
	}
	if _, err := e.store.GetPackage(ctx, tenantID, regB, "left-pad"); err != nil {
		t.Fatalf("package in B after unpublishing A's: %v", err)
	}
}

// A registry id of another tenant finds nothing, even for an existing package.
func TestStore_RegistryOfAnotherTenantFindsNothing(t *testing.T) {
	e := setup(t)
	tenantA := e.tenant(t)
	tenantB := e.tenant(t)
	regA := e.hostedRegistry(t, tenantA)
	ctx := context.Background()

	if _, _, err := e.store.PublishVersion(ctx, tenantA, regA, "left-pad", testVersion("1.0.0"), nil, noop); err != nil {
		t.Fatalf("PublishVersion: %v", err)
	}
	if _, err := e.store.GetPackage(ctx, tenantB, regA, "left-pad"); !errors.Is(err, npmpackage.ErrNotFound) {
		t.Fatalf("GetPackage as tenant B: err = %v, want ErrNotFound", err)
	}
	if _, _, err := e.store.RemovePackage(ctx, tenantB, regA, "left-pad", npmpackage.Removal{Rev: 1}); !errors.Is(err, npmpackage.ErrNotFound) {
		t.Fatalf("RemovePackage as tenant B: err = %v, want ErrNotFound", err)
	}
	if _, err := e.store.GetPackage(ctx, tenantA, regA, "left-pad"); err != nil {
		t.Fatalf("package after the foreign unpublish: %v", err)
	}
}

// Every write bumps the package's rev in its own transaction.
func TestStore_RevBumpsOnEveryWrite(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	rev := func() int64 {
		t.Helper()
		pkg, err := e.store.GetPackage(ctx, tenantID, registryID, "left-pad")
		if err != nil {
			t.Fatalf("GetPackage: %v", err)
		}
		return pkg.Rev
	}

	pkg, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", testVersion("1.0.0"), nil, noop)
	if err != nil {
		t.Fatalf("publish 1.0.0: %v", err)
	}
	want := int64(1)
	if pkg.Rev != want || rev() != want {
		t.Fatalf("rev after the first publish = %d/%d, want %d", pkg.Rev, rev(), want)
	}

	steps := []struct {
		name string
		do   func() error
	}{
		{"publish second version", func() error {
			_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", testVersion("1.1.0"), nil, noop)
			return err
		}},
		{"set dist-tag", func() error {
			_, err := e.store.SetDistTag(ctx, tenantID, registryID, "left-pad", "latest", "1.1.0")
			return err
		}},
		{"delete dist-tag", func() error {
			_, err := e.store.DeleteDistTag(ctx, tenantID, registryID, "left-pad", "latest")
			return err
		}},
		{"deprecate", func() error {
			_, err := e.store.SetDeprecations(ctx, tenantID, registryID, "left-pad", rev(), map[string]string{"1.0.0": "old"})
			return err
		}},
		{"unpublish a version", func() error {
			_, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, "left-pad", "1.1.0", npmpackage.Removal{Rev: rev()})
			return err
		}},
	}
	for _, step := range steps {
		if err := step.do(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		want++
		if got := rev(); got != want {
			t.Fatalf("rev after %s = %d, want %d", step.name, got, want)
		}
	}
}

// A failed write leaves rev as it was.
func TestStore_RevUnchangedByFailedWrite(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", testVersion("1.0.0"), nil, noop); err != nil {
		t.Fatalf("PublishVersion: %v", err)
	}
	if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", testVersion("1.0.0"), nil, noop); !errors.Is(err, npmpackage.ErrVersionExists) {
		t.Fatalf("duplicate: err = %v", err)
	}
	if _, err := e.store.SetDistTag(ctx, tenantID, registryID, "left-pad", "x", "9.9.9"); !errors.Is(err, npmpackage.ErrNotFound) {
		t.Fatalf("SetDistTag to a missing version: err = %v", err)
	}
	pkg, err := e.store.GetPackage(ctx, tenantID, registryID, "left-pad")
	if err != nil {
		t.Fatalf("GetPackage: %v", err)
	}
	if pkg.Rev != 1 {
		t.Fatalf("rev after failed writes = %d, want 1", pkg.Rev)
	}
}

// Writes that carry the revision the client read change nothing when it is
// stale, and a current one succeeds.
func TestStore_StaleRevisionChangesNothing(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	for _, v := range []string{"1.0.0", "1.1.0"} {
		if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", testVersion(v), map[string]string{"latest": v}, noop); err != nil {
			t.Fatalf("publish %s: %v", v, err)
		}
	}
	pkg, err := e.store.GetPackage(ctx, tenantID, registryID, "left-pad")
	if err != nil || pkg.Rev != 2 {
		t.Fatalf("package = %+v, %v; want rev 2", pkg, err)
	}
	stale := pkg.Rev - 1

	if _, err := e.store.SetDeprecations(ctx, tenantID, registryID, "left-pad", stale, map[string]string{"1.0.0": "old"}); !errors.Is(err, npmpackage.ErrRevConflict) {
		t.Fatalf("SetDeprecations at a stale rev: err = %v, want ErrRevConflict", err)
	}
	if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, "left-pad", "1.0.0", npmpackage.Removal{Rev: stale}); !errors.Is(err, npmpackage.ErrRevConflict) {
		t.Fatalf("RemoveVersion at a stale rev: err = %v, want ErrRevConflict", err)
	}
	if _, _, err := e.store.RemovePackage(ctx, tenantID, registryID, "left-pad", npmpackage.Removal{Rev: stale}); !errors.Is(err, npmpackage.ErrRevConflict) {
		t.Fatalf("RemovePackage at a stale rev: err = %v, want ErrRevConflict", err)
	}

	versions, err := e.store.ListVersions(ctx, tenantID, registryID, "left-pad")
	if err != nil || len(versions) != 2 {
		t.Fatalf("versions after refused writes = %v, %v; want both", versions, err)
	}
	for _, v := range versions {
		if v.Deprecated != "" {
			t.Fatalf("a refused deprecate changed %s", v.Version)
		}
	}
	after, _ := e.store.GetPackage(ctx, tenantID, registryID, "left-pad")
	if after.Rev != pkg.Rev {
		t.Fatalf("rev after refused writes = %d, want %d", after.Rev, pkg.Rev)
	}

	if _, err := e.store.SetDeprecations(ctx, tenantID, registryID, "left-pad", pkg.Rev, map[string]string{"1.0.0": "old"}); err != nil {
		t.Fatalf("SetDeprecations at the current rev: %v", err)
	}
}

// A publish applies its dist-tags in the version's own transaction: a tag
// pointing at an unpublished version fails the publish with no version, no
// tag, no blob write and no rev change.
func TestStore_PublishDistTagsAreInTheVersionTransaction(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", testVersion("1.0.0"), map[string]string{"latest": "1.0.0"}, noop); err != nil {
		t.Fatalf("publish 1.0.0: %v", err)
	}

	calls := 0
	counting := func(context.Context) error { calls++; return nil }
	_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", testVersion("1.1.0"), map[string]string{"latest": "1.1.0", "next": "9.9.9"}, counting)
	if !errors.Is(err, npmpackage.ErrInvalidDistTag) {
		t.Fatalf("publish with a dangling tag: err = %v, want ErrInvalidDistTag", err)
	}
	if calls != 0 {
		t.Fatalf("the blob was written %d times for a publish that fails", calls)
	}
	if _, err := e.store.GetVersion(ctx, tenantID, registryID, "left-pad", "1.1.0"); !errors.Is(err, npmpackage.ErrNotFound) {
		t.Fatalf("version 1.1.0 exists after the failed publish: err = %v", err)
	}
	pkg, _ := e.store.GetPackage(ctx, tenantID, registryID, "left-pad")
	if pkg.Rev != 1 || pkg.DistTags["latest"] != "1.0.0" || len(pkg.DistTags) != 1 {
		t.Fatalf("package after the failed publish = rev %d tags %v", pkg.Rev, pkg.DistTags)
	}

	// A new package gets its tags and starts at rev 1; a later publish bumps once.
	pkg, _, err = e.store.PublishVersion(ctx, tenantID, registryID, "right-pad", testVersion("1.0.0"), map[string]string{"latest": "1.0.0", "beta": "1.0.0"}, noop)
	if err != nil || pkg.Rev != 1 || pkg.DistTags["beta"] != "1.0.0" {
		t.Fatalf("first publish: %+v, %v", pkg, err)
	}
	pkg, _, err = e.store.PublishVersion(ctx, tenantID, registryID, "right-pad", testVersion("1.1.0"), map[string]string{"latest": "1.1.0"}, noop)
	if err != nil || pkg.Rev != 2 || pkg.DistTags["latest"] != "1.1.0" || pkg.DistTags["beta"] != "1.0.0" {
		t.Fatalf("second publish: %+v, %v", pkg, err)
	}
}

// Unpublishing a version drops the tags that pointed at it, or applies the
// client's replacement tags when they all point at remaining versions.
func TestStore_UnpublishVersionDistTags(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	for _, v := range []string{"1.0.0", "1.1.0", "1.2.0"} {
		if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", testVersion(v), map[string]string{"latest": v}, noop); err != nil {
			t.Fatalf("publish %s: %v", v, err)
		}
	}
	if _, err := e.store.SetDistTag(ctx, tenantID, registryID, "left-pad", "old", "1.0.0"); err != nil {
		t.Fatal(err)
	}
	pkg, _ := e.store.GetPackage(ctx, tenantID, registryID, "left-pad")

	if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, "left-pad", "1.0.0", npmpackage.Removal{Rev: pkg.Rev, DistTags: map[string]string{"latest": "1.0.0"}}); !errors.Is(err, npmpackage.ErrInvalidDistTag) {
		t.Fatalf("replacement tags pointing at the removed version: err = %v, want ErrInvalidDistTag", err)
	}
	if _, err := e.store.GetVersion(ctx, tenantID, registryID, "left-pad", "1.0.0"); err != nil {
		t.Fatalf("1.0.0 lost by the refused unpublish: %v", err)
	}

	after, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, "left-pad", "1.0.0", npmpackage.Removal{Rev: pkg.Rev})
	if err != nil {
		t.Fatalf("RemoveVersion: %v", err)
	}
	if _, ok := after.DistTags["old"]; ok || after.DistTags["latest"] != "1.2.0" || after.Rev != pkg.Rev+1 {
		t.Fatalf("package after unpublish = rev %d tags %v", after.Rev, after.DistTags)
	}

	after, _, err = e.store.RemoveVersion(ctx, tenantID, registryID, "left-pad", "1.2.0", npmpackage.Removal{Rev: after.Rev, DistTags: map[string]string{"latest": "1.1.0"}})
	if err != nil || after.DistTags["latest"] != "1.1.0" {
		t.Fatalf("unpublish with replacement tags: %+v, %v", after, err)
	}
}

// Concurrent first publishes of different versions of one new package all
// succeed: the package row is created once and the others wait for it.
func TestStore_ConcurrentFirstPublishesAllSucceed(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	const n = 8
	errs := make([]error, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v := fmt.Sprintf("1.0.%d", i)
			<-start
			_, _, errs[i] = e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", testVersion(v), map[string]string{"latest": v}, noop)
		}()
	}
	close(start)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("publisher %d: %v", i, err)
		}
	}
	pkg, err := e.store.GetPackage(ctx, tenantID, registryID, "left-pad")
	if err != nil || pkg.Rev != n {
		t.Fatalf("package = %+v, %v; want rev %d", pkg, err, n)
	}
}

// HostedNames reports the tenant's package rows across its registries and
// nothing of another tenant's.
func TestStore_HostedNames(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "@acme/secret", testVersion("1.0.0"), nil, noop); err != nil {
		t.Fatalf("PublishVersion: %v", err)
	}

	got, err := e.store.HostedNames(ctx, tenantID, []string{"@acme/secret", "lodash"})
	if err != nil {
		t.Fatalf("HostedNames: %v", err)
	}
	if len(got) != 1 || !got["@acme/secret"] {
		t.Fatalf("HostedNames = %v, want only @acme/secret", got)
	}

	other, err := e.store.HostedNames(ctx, "00000000-0000-0000-0000-000000000000", []string{"@acme/secret"})
	if err != nil {
		t.Fatalf("HostedNames other tenant: %v", err)
	}
	if len(other) != 0 {
		t.Fatalf("HostedNames for another tenant = %v, want none", other)
	}
}
