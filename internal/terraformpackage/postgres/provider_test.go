package postgres_test

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

func testProviderVersion(version string) terraformpackage.ProviderVersion {
	key, err := terraformpackage.VersionKey(version)
	if err != nil {
		panic(err)
	}
	v := terraformpackage.DisplayVersion(version)
	return terraformpackage.ProviderVersion{
		Version: v, VersionKey: key, Protocols: []string{"5.0"},
		ShasumsDigest: "s", ShasumsSize: 10, SignatureDigest: "g", SigningKeyID: uuid.NewString(),
		Packages: []terraformpackage.ProviderPackage{
			{OS: "linux", Arch: "amd64", Filename: "terraform-provider-random_" + v + "_linux_amd64.zip", SHA256: "aa", SizeBytes: 3},
			{OS: "darwin", Arch: "arm64", Filename: "terraform-provider-random_" + v + "_darwin_arm64.zip", SHA256: "bb", SizeBytes: 4},
		},
	}
}

func TestProviders_PublishAndRead(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	in := testProviderVersion("1.2.3")
	if _, _, err := f.providers.PublishProviderVersion(ctx, f.tenant, f.a, ns, "random", in, ok); err != nil {
		t.Fatal(err)
	}
	prov, vs, err := f.providers.ListProviderVersions(ctx, f.tenant, f.a, ns, "random")
	if err != nil || len(vs) != 1 || prov.Type != "random" {
		t.Fatalf("ListProviderVersions = %+v %+v, %v", prov, vs, err)
	}
	got := vs[0]
	if got.SigningKeyID != in.SigningKeyID || len(got.Packages) != 2 || got.Protocols[0] != "5.0" {
		t.Fatalf("version = %+v, want the stored signing key, two packages and protocol 5.0", got)
	}
	if p, ok := got.Package("darwin", "arm64"); !ok || p.SHA256 != "bb" || p.SizeBytes != 4 {
		t.Fatalf("darwin_arm64 package = %+v, %v", p, ok)
	}
	one, err := f.providers.GetProviderVersion(ctx, f.tenant, f.a, ns, "random", "1.2.3")
	if err != nil || len(one.Packages) != 2 || one.ShasumsDigest != "s" {
		t.Fatalf("GetProviderVersion = %+v, %v", one, err)
	}
}

func TestProviders_StoreCallbackIsTheClaim(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	errWrite := errors.New("blob write failed")
	if _, _, err := f.providers.PublishProviderVersion(ctx, f.tenant, f.a, ns, "random", testProviderVersion("1.0.0"), func(context.Context) error { return errWrite }); !errors.Is(err, errWrite) {
		t.Fatalf("err = %v, want %v", err, errWrite)
	}
	var rows int
	for _, table := range []string{"terraform_providers", "terraform_provider_versions", "terraform_provider_packages"} {
		if err := f.db.NewSelect().TableExpr(table).ColumnExpr("count(*)").Where("registry_id = ?", f.a).Scan(ctx, &rows); err != nil || rows != 0 {
			t.Fatalf("%s rows after a failed upload = %d, %v; want none", table, rows, err)
		}
	}
	calls := 0
	counting := func(context.Context) error { calls++; return nil }
	if _, _, err := f.providers.PublishProviderVersion(ctx, f.tenant, f.a, ns, "random", testProviderVersion("1.0.0"), counting); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.providers.PublishProviderVersion(ctx, f.tenant, f.a, ns, "random", testProviderVersion("v1.0.0+x"), counting); !errors.Is(err, terraformpackage.ErrVersionExists) {
		t.Fatalf("duplicate: err = %v, want ErrVersionExists", err)
	}
	if calls != 1 {
		t.Fatalf("store calls = %d, want 1", calls)
	}
}

func TestProviders_PendingClaimIsInvisible(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	entered, release := make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _, _ = f.providers.PublishProviderVersion(ctx, f.tenant, f.a, ns, "random", testProviderVersion("1.0.0"), func(context.Context) error {
			close(entered)
			<-release
			return nil
		})
	}()
	<-entered
	if _, _, err := f.providers.PublishProviderVersion(ctx, f.tenant, f.a, ns, "random", testProviderVersion("1.0.0"), func(context.Context) error {
		t.Error("store ran for a held claim")
		return nil
	}); !errors.Is(err, terraformpackage.ErrVersionPending) {
		t.Fatalf("second upload: err = %v, want ErrVersionPending", err)
	}
	if _, _, err := f.providers.ListProviderVersions(ctx, f.tenant, f.a, ns, "random"); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Errorf("a pending version is listed: %v", err)
	}
	close(release)
	wg.Wait()
	if _, vs, err := f.providers.ListProviderVersions(ctx, f.tenant, f.a, ns, "random"); err != nil || len(vs) != 1 {
		t.Fatalf("after the upload: %d versions, %v", len(vs), err)
	}
}

func TestProviders_ScopedByRegistryAndTenant(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, _, err := f.providers.PublishProviderVersion(ctx, f.tenant, f.a, ns, "random", testProviderVersion("1.0.0"), ok); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.providers.ListProviderVersions(ctx, f.tenant, f.b, ns, "random"); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Fatalf("registry b sees registry a's provider: %v", err)
	}
	if _, _, err := f.providers.PublishProviderVersion(ctx, f.tenant, f.b, ns, "random", testProviderVersion("1.0.0"), ok); err != nil {
		t.Fatalf("same version in another registry: %v", err)
	}
	const otherTenant = "00000000-0000-0000-0000-000000000000"
	if _, err := f.providers.GetProviderVersion(ctx, otherTenant, f.a, ns, "random", "1.0.0"); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Fatalf("another tenant gets the version: %v", err)
	}
}

func TestProviders_TombstoneRefusesReupload(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, _, err := f.tombs.Add(ctx, f.tenant, f.a, registries.Terraform, "acme/random", "1.0.0", tombstones.KindPurged, "test", ""); err != nil {
		t.Fatal(err)
	}
	called := false
	store := func(context.Context) error { called = true; return nil }
	if _, _, err := f.providers.PublishProviderVersion(ctx, f.tenant, f.a, ns, "random", testProviderVersion("v1.0.0+rebuild"), store); !errors.Is(err, terraformpackage.ErrVersionRemoved) {
		t.Fatalf("err = %v, want ErrVersionRemoved", err)
	}
	if called {
		t.Fatal("store ran for a tombstoned version")
	}
	if _, _, err := f.providers.ListProviderVersions(ctx, f.tenant, f.a, ns, "random"); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Fatalf("a refused upload left a provider: %v", err)
	}
	if _, _, err := f.providers.PublishProviderVersion(ctx, f.tenant, f.a, ns, "random", testProviderVersion("1.0.1"), ok); err != nil {
		t.Fatalf("another version: %v", err)
	}
}

func TestProviders_ConcurrentUploads(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	const n = 6
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, errs[i] = f.providers.PublishProviderVersion(ctx, f.tenant, f.a, ns, "conc", testProviderVersion("1.0."+strconv.Itoa(i)), ok)
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("upload %d: %v", i, err)
		}
	}
	if _, vs, err := f.providers.ListProviderVersions(ctx, f.tenant, f.a, ns, "conc"); err != nil || len(vs) != n {
		t.Fatalf("ListProviderVersions = %d versions, %v; want %d", len(vs), err, n)
	}
}
