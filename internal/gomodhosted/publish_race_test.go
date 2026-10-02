package gomodhosted_test

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/db"
	gomodpackagepg "github.com/kurra-dev/kurra/internal/gomodpackage/postgres"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// newPostgresGoModulePublishRouter is newGoModulePublishTestDeps backed by
// the real gomodpackage/postgres store, so the unique index arbitrates
// concurrent uploads. KURRA_TEST_DATABASE_URL unset self-skips.
func newPostgresGoModulePublishRouter(t *testing.T) (http.Handler, string) {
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
	slug := "gomod-race-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", slug)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}

	deps := newGoModulePublishTestDepsWithStore(t, true, gomodpackagepg.New(database))
	deps.Tokens = &fakeTokenStore{
		validToken: "cg_test",
		principal:  auth.Principal{TenantID: tenant.ID, OrganizationID: organization.ID, Role: tenancy.RoleMember, RoleID: string(tenancy.RoleMember)},
	}
	return api.NewRouter(deps), tenant.ID
}

// TestGoModuleUpload_ConcurrentSameVersion_KeepsWinnersZip checks
// concurrent uploads: of N racing uploads of one version with different
// bytes, exactly one wins, the rest get 409, and the served .zip and .mod
// are both the winner's.
func TestGoModuleUpload_ConcurrentSameVersion_KeepsWinnersZip(t *testing.T) {
	router, tenantID := newPostgresGoModulePublishRouter(t)
	const n = 8
	const modulePath = "example.com/acme/race"

	zips := make([][]byte, n)
	reqs := make([]*http.Request, n)
	for i := range n {
		zips[i] = buildModuleZipWith(t, modulePath, "v1.0.0", fmt.Sprintf("1.%d", 20+i), fmt.Sprintf("package foo // uploader %d\n", i))
		reqs[i] = newUploadRequest(t, "cg_test", tenantID, modulePath, "v1.0.0", zips[i])
	}

	codes := make([]int, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, reqs[i])
			codes[i] = rec.Code
		}()
	}
	close(start)
	wg.Wait()

	created := 0
	for i, code := range codes {
		switch code {
		case http.StatusCreated:
			created++
		case http.StatusConflict:
		default:
			t.Fatalf("uploader %d: status = %d, want 201 or 409", i, code)
		}
	}
	if created != 1 {
		t.Fatalf("created = %d of %d, want exactly 1 (codes %v)", created, n, codes)
	}

	rec := doGoModRequest(router, "/go/"+modulePath+"/@v/v1.0.0.zip", "cg_test")
	if rec.Code != http.StatusOK {
		t.Fatalf("zip GET status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	winner := -1
	for i, z := range zips {
		if bytes.Equal(rec.Body.Bytes(), z) {
			winner = i
		}
	}
	if winner < 0 || codes[winner] != http.StatusCreated {
		t.Fatalf("served zip is uploader %d's (codes %v), want the 201 winner's", winner, codes)
	}

	rec = doGoModRequest(router, "/go/"+modulePath+"/@v/v1.0.0.mod", "cg_test")
	if want := fmt.Sprintf("module %s\n\ngo 1.%d\n", modulePath, 20+winner); rec.Code != http.StatusOK || rec.Body.String() != want {
		t.Fatalf("mod GET: status = %d, body = %q, want the winner's %q", rec.Code, rec.Body.String(), want)
	}
}
