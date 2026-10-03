package nugethosted_test

import (
	"bytes"
	"context"
	"encoding/json"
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
	"github.com/kurra-dev/kurra/internal/nugethosted"
	nugetpackagepg "github.com/kurra-dev/kurra/internal/nugetpackage/postgres"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// newPostgresNuGetPublishRouter is newNuGetPublishTestDeps backed by the
// real nugetpackage/postgres store, so the unique index arbitrates
// concurrent pushes. KURRA_TEST_DATABASE_URL unset self-skips.
func newPostgresNuGetPublishRouter(t *testing.T) http.Handler {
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
	slug := "nuget-race-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", slug)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}

	deps := newNuGetPublishTestDeps(t, true)
	deps.Tokens = &fakeTokenStore{
		validToken: "cg_test",
		principal:  auth.Principal{TenantID: tenant.ID, OrganizationID: organization.ID, Role: tenancy.RoleMember, RoleID: string(tenancy.RoleMember)},
	}
	deps.NuGetHosted.(*nugethosted.Handler).Store = nugetpackagepg.New(database)
	return api.NewRouter(deps)
}

// TestNuGetPush_ConcurrentSameVersion_KeepsWinnersPackage checks
// concurrent pushes: of N racing pushes of one version with different
// bytes, exactly one wins, the rest get 409, and the served .nupkg is the
// winner's (its description matches the stored .nuspec).
func TestNuGetPush_ConcurrentSameVersion_KeepsWinnersPackage(t *testing.T) {
	router := newPostgresNuGetPublishRouter(t)
	const n = 8

	bodies := make([][]byte, n)
	for i := range n {
		bodies[i] = buildNupkgWithDescription(t, "Race.Widgets", "1.0.0", fmt.Sprintf("bytes-from-pusher-%d", i))
	}

	reqs := make([]*http.Request, n)
	for i := range n {
		reqs[i] = newPushRequest(t, "cg_test", bodies[i])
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
			t.Fatalf("pusher %d: status = %d, want 201 or 409", i, code)
		}
	}
	if created != 1 {
		t.Fatalf("created = %d of %d, want exactly 1 (codes %v)", created, n, codes)
	}

	rec := doNuGetRequest(router, http.MethodGet, "/nuget/v3-flatcontainer/race.widgets/1.0.0/race.widgets.nuspec", "cg_test")
	if rec.Code != http.StatusOK {
		t.Fatalf("nuspec GET status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var nuspec struct {
		Description string `json:"description"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &nuspec); err != nil {
		t.Fatalf("invalid nuspec JSON: %v", err)
	}

	rec = doNuGetRequest(router, http.MethodGet, "/nuget/v3-flatcontainer/race.widgets/1.0.0/race.widgets.1.0.0.nupkg", "cg_test")
	if rec.Code != http.StatusOK {
		t.Fatalf("package GET status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	winner := -1
	for i, b := range bodies {
		if bytes.Equal(rec.Body.Bytes(), b) {
			winner = i
		}
	}
	if winner < 0 || codes[winner] != http.StatusCreated {
		t.Fatalf("served .nupkg is pusher %d's (codes %v), want the 201 winner's", winner, codes)
	}
	if want := fmt.Sprintf("bytes-from-pusher-%d", winner); nuspec.Description != want {
		t.Fatalf("stored nuspec description = %q, served .nupkg is %q", nuspec.Description, want)
	}
}
