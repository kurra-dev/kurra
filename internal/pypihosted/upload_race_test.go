package pypihosted_test

import (
	"context"
	"net/http"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/auth/authtest"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	pypipackagepg "github.com/kurra-dev/kurra/internal/pypipackage/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	reservationspg "github.com/kurra-dev/kurra/internal/reservations/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// newPostgresEnv is newEnv backed by the real pypipackage and registries
// stores, so the database's unique keys arbitrate concurrent uploads, with a
// fresh tenant owning a hosted registry "main". KURRA_TEST_DATABASE_URL
// unset self-skips.
func newPostgresEnv(t *testing.T) *env {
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
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", "pypi-hosted-"+strconv.FormatInt(time.Now().UnixNano(), 36))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	regStore := registriespg.New(database, "")
	off := false
	hostedReg, err := regStore.Create(ctx, registries.Registry{TenantID: tenant.ID, Ecosystem: ecosystem.PyPI, Kind: registries.KindHosted, Slug: hostedSlug, DisplayName: "main", StrictMode: &off})
	if err != nil {
		t.Fatalf("create hosted registry: %v", err)
	}

	e := newEnv(t)
	e.deps.Tokens = authtest.NewTokenStore(map[string]auth.Principal{
		"kurra_test": {TenantID: tenant.ID, OrganizationID: organization.ID, UserID: "user-pg", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
		tokenAdmin:   {TenantID: tenant.ID, OrganizationID: organization.ID, UserID: "user-pg-admin", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin)},
	})
	e.deps.Registries = regStore
	e.deps.RegistryResolver = registries.NewResolver(regStore)
	e.handler.Store = pypipackagepg.New(database)
	e.handler.Reservations = reservationspg.New(database)
	e.database = database
	e.tenant, e.hosted = tenant.ID, hostedReg.ID
	e.ageRemovals = func(name string, d time.Duration) {
		for _, table := range []string{"pypi_releases", "pypi_package_files"} {
			_, err := database.NewRaw("UPDATE "+table+" SET removed_at = removed_at - make_interval(secs => ?) WHERE removed_at IS NOT NULL AND tenant_id = ? AND registry_id = ? AND package_id IN (SELECT id FROM pypi_packages WHERE normalized_name = ?)",
				d.Seconds(), tenant.ID, hostedReg.ID, name).Exec(ctx)
			if err != nil {
				t.Fatalf("age removals: %v", err)
			}
		}
	}
	return e
}

// Of several concurrent uploads of one filename with different bytes,
// exactly one wins against the real store; the others are told the file
// exists or to retry, and the served file is the winner's (its sha256
// matches the index's hash).
func TestUpload_Postgres_ConcurrentSameFile_KeepsWinnersFile(t *testing.T) {
	e := newPostgresEnv(t)
	router := e.router()
	const n = 8

	codes := make([]int, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			codes[i] = upload(t, router, uploadSpec{name: "race-pkg", content: []byte("bytes-from-uploader-" + strconv.Itoa(i))}).Code
		}()
	}
	close(start)
	wg.Wait()

	won := 0
	for i, code := range codes {
		switch code {
		case http.StatusOK:
			won++
		case http.StatusBadRequest, http.StatusServiceUnavailable:
		default:
			t.Fatalf("uploader %d: status = %d, want 200, 400 or 503", i, code)
		}
	}
	if won != 1 {
		t.Fatalf("winners = %d of %d, want exactly 1 (codes %v)", won, n, codes)
	}

	doc := getIndex(t, e, "/pypi/main/simple/race-pkg/", "kurra_test")
	if len(doc.Files) != 1 {
		t.Fatalf("index files = %+v, want exactly 1", doc.Files)
	}
	rec := get(router, "/pypi/main/files/race-pkg/race-pkg-1.0.0.tar.gz", "kurra_test")
	if sha, _, _ := digests(rec.Body.Bytes()); rec.Code != http.StatusOK || sha != doc.Files[0].Hashes["sha256"] {
		t.Fatalf("served file %q has sha256 %s, index says %s", rec.Body.String(), sha, doc.Files[0].Hashes["sha256"])
	}
}

// Uploads of the same bytes racing each other never fail for good: each is
// 200 or 503, and afterwards the file is served.
func TestUpload_Postgres_ConcurrentIdenticalFile_NoneFails(t *testing.T) {
	e := newPostgresEnv(t)
	router := e.router()
	const n = 8

	codes := make([]int, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			codes[i] = upload(t, router, uploadSpec{name: "race-same", content: []byte("same bytes")}).Code
		}()
	}
	close(start)
	wg.Wait()

	ok := 0
	for i, code := range codes {
		switch code {
		case http.StatusOK:
			ok++
		case http.StatusServiceUnavailable:
		default:
			t.Fatalf("uploader %d: status = %d, want 200 or 503", i, code)
		}
	}
	if ok == 0 {
		t.Fatalf("no upload succeeded (codes %v)", codes)
	}
	if rec := get(router, "/pypi/main/files/race-same/race-same-1.0.0.tar.gz", "kurra_test"); rec.Code != http.StatusOK || rec.Body.String() != "same bytes" {
		t.Fatalf("file GET: status = %d, body = %q", rec.Code, rec.Body.String())
	}
}

// With the real store: the removal and the tombstone survive, the same
// release cannot be uploaded to again, and the registry stays usable.
func TestUpload_Postgres_RemovalTombstonesTheRelease(t *testing.T) {
	e := newPostgresEnv(t)
	router := e.router()
	mustUpload(t, router, uploadSpec{name: "gone-pkg", content: []byte("bytes")})

	reg, err := e.deps.Registries.FindBySlug(t.Context(), e.tenant, ecosystem.PyPI, hostedSlug)
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/tenants/" + reg.TenantID + "/registries/" + reg.ID + "/pypi-packages/gone-pkg/1.0"
	if rec := doAdminRequest(router, http.MethodDelete, path, tokenAdmin); rec.Code != http.StatusNoContent {
		t.Fatalf("remove: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec := get(router, "/pypi/main/files/gone-pkg/gone-pkg-1.0.0.tar.gz", "kurra_test"); rec.Code != http.StatusNotFound {
		t.Fatalf("file after removal: status = %d, want 404", rec.Code)
	}
	if rec := upload(t, router, uploadSpec{name: "gone-pkg", version: "1.0.0.0", filename: "gone-pkg-1.0.0.0.tar.gz"}); rec.Code != http.StatusForbidden {
		t.Fatalf("upload of the removed version: status = %d, want 403", rec.Code)
	}
	mustUpload(t, router, uploadSpec{name: "gone-pkg", version: "2.0.0"})
}
