package terraformhosted_test

import (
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
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	terraformpackagepg "github.com/kurra-dev/kurra/internal/terraformpackage/postgres"
)

// newPostgresTFModulePublishRouter is newTFModulePublishTestDeps backed by
// the real terraformpackage/postgres store, so the unique index arbitrates
// concurrent uploads. KURRA_TEST_DATABASE_URL unset self-skips.
func newPostgresTFModulePublishRouter(t *testing.T) (http.Handler, string) {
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
	slug := "tfmodule-race-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", slug)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}

	deps := newTFModulePublishTestDepsWithStore(t, true, terraformpackagepg.New(database))
	deps.Tokens = &fakeTokenStore{
		validToken: "cg_test",
		principal:  auth.Principal{TenantID: tenant.ID, OrganizationID: organization.ID, Role: tenancy.RoleMember, RoleID: string(tenancy.RoleMember)},
	}
	return api.NewRouter(deps), tenant.ID
}

// TestTFModuleUpload_ConcurrentSameVersion_KeepsWinnersArchive is
// checks concurrent uploads: of N racing uploads of one version with
// different bytes, exactly one wins, the rest get 409, and the served
// archive is the winner's.
func TestTFModuleUpload_ConcurrentSameVersion_KeepsWinnersArchive(t *testing.T) {
	router, tenantID := newPostgresTFModulePublishRouter(t)
	const n = 8

	archives := make([]string, n)
	reqs := make([]*http.Request, n)
	for i := range n {
		archives[i] = fmt.Sprintf("archive from uploader %d", i)
		reqs[i] = newUploadRequest(t, "cg_test", tenantID, "acme", "race", "aws", "1.0.0", archives[i])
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

	rec := fetchArchive(t, router, "acme", "race", "aws", "1.0.0")
	if rec.Code != http.StatusOK {
		t.Fatalf("archive GET status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	winner := -1
	for i, a := range archives {
		if rec.Body.String() == a {
			winner = i
		}
	}
	if winner < 0 || codes[winner] != http.StatusCreated {
		t.Fatalf("served archive is uploader %d's (codes %v), want the 201 winner's", winner, codes)
	}
}
