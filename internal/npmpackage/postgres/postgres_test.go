package postgres_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/npmpackage"
	npmpackagepg "github.com/kurra-dev/kurra/internal/npmpackage/postgres"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

type env struct {
	store *npmpackagepg.Store
	regs  *registriespg.Store
	org   *orgpg.Store
	ten   *tenancypg.Store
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
		TenantID: tenantID, Ecosystem: registries.NPM, Kind: registries.KindHosted, Slug: slug, DisplayName: slug,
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
	_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", testVersion("1.0.0"), func(context.Context) error { return errWrite })
	if !errors.Is(err, errWrite) {
		t.Fatalf("PublishVersion with failing store: err = %v, want %v", err, errWrite)
	}
	if _, err := e.store.GetPackage(ctx, tenantID, registryID, "left-pad"); !errors.Is(err, npmpackage.ErrNotFound) {
		t.Fatalf("GetPackage after rolled-back publish: err = %v, want ErrNotFound", err)
	}

	calls := 0
	countingStore := func(context.Context) error { calls++; return nil }
	if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", testVersion("1.0.0"), countingStore); err != nil {
		t.Fatalf("retry PublishVersion: %v", err)
	}
	if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", testVersion("1.0.0"), countingStore); !errors.Is(err, npmpackage.ErrVersionExists) {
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
	if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", first, noop); err != nil {
		t.Fatalf("PublishVersion: %v", err)
	}
	second := testVersion("v1.0.0")
	second.VersionKey = first.VersionKey
	if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", second, noop); !errors.Is(err, npmpackage.ErrVersionExists) {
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

	if _, _, err := e.store.PublishVersion(ctx, tenantID, regA, "left-pad", testVersion("1.0.0"), noop); err != nil {
		t.Fatalf("publish to A: %v", err)
	}
	if _, err := e.store.GetPackage(ctx, tenantID, regB, "left-pad"); !errors.Is(err, npmpackage.ErrNotFound) {
		t.Fatalf("GetPackage in B: err = %v, want ErrNotFound", err)
	}
	// The same version is free in B.
	if _, _, err := e.store.PublishVersion(ctx, tenantID, regB, "left-pad", testVersion("1.0.0"), noop); err != nil {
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
	if err := e.store.UnpublishPackage(ctx, tenantID, regA, "left-pad"); err != nil {
		t.Fatalf("UnpublishPackage in A: %v", err)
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

	if _, _, err := e.store.PublishVersion(ctx, tenantA, regA, "left-pad", testVersion("1.0.0"), noop); err != nil {
		t.Fatalf("PublishVersion: %v", err)
	}
	if _, err := e.store.GetPackage(ctx, tenantB, regA, "left-pad"); !errors.Is(err, npmpackage.ErrNotFound) {
		t.Fatalf("GetPackage as tenant B: err = %v, want ErrNotFound", err)
	}
	if err := e.store.UnpublishPackage(ctx, tenantB, regA, "left-pad"); !errors.Is(err, npmpackage.ErrNotFound) {
		t.Fatalf("UnpublishPackage as tenant B: err = %v, want ErrNotFound", err)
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

	pkg, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", testVersion("1.0.0"), noop)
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
			_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", testVersion("1.1.0"), noop)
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
			return e.store.SetDeprecated(ctx, tenantID, registryID, "left-pad", "1.0.0", "old")
		}},
		{"unpublish a version", func() error {
			return e.store.UnpublishVersion(ctx, tenantID, registryID, "left-pad", "1.1.0")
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

	if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", testVersion("1.0.0"), noop); err != nil {
		t.Fatalf("PublishVersion: %v", err)
	}
	if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", testVersion("1.0.0"), noop); !errors.Is(err, npmpackage.ErrVersionExists) {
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

// HostedNames reports the tenant's package rows across its registries and
// nothing of another tenant's.
func TestStore_HostedNames(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "@acme/secret", testVersion("1.0.0"), noop); err != nil {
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
