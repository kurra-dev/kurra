package mavenhosted_test

import (
	"context"
	"crypto/sha1" //nolint:gosec // verifying kurra's own server-computed checksum
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/mavenhosted"
	mavenpackagepg "github.com/kurra-dev/kurra/internal/mavenpackage/postgres"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// newPostgresMavenPublishRouter is newMavenHostedTestDeps backed by the
// real mavenpackage/postgres store, so the unique indexes arbitrate
// concurrent deploys. KURRA_TEST_DATABASE_URL unset self-skips.
func newPostgresMavenPublishRouter(t *testing.T) http.Handler {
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
	slug := "maven-race-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", slug)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}

	deps, _ := newMavenHostedTestDeps(t, true)
	deps.Tokens = &fakeTokenStore{
		validToken: "cg_test",
		principal:  auth.Principal{TenantID: tenant.ID, OrganizationID: organization.ID, Role: tenancy.RoleMember, RoleID: string(tenancy.RoleMember)},
	}
	deps.MavenHosted.(*mavenhosted.Handler).Store = mavenpackagepg.New(database)
	return api.NewRouter(deps)
}

// racePuts PUTs bodies[i] to paths[i] concurrently and returns each status.
func racePuts(router http.Handler, paths []string, bodies [][]byte) []int {
	codes := make([]int, len(paths))
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range paths {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			codes[i] = doMavenRequest(router, http.MethodPut, paths[i], "cg_test", bodies[i]).Code
		}()
	}
	close(start)
	wg.Wait()
	return codes
}

// TestMavenDeploy_ConcurrentSamePath_KeepsWinnersFile checks
// concurrent deploys: of N racing deploys of one release path with
// different bytes, exactly one wins, the rest get 409, and the served
// file is the winner's (its sha1 matches the server-computed .sha1).
func TestMavenDeploy_ConcurrentSamePath_KeepsWinnersFile(t *testing.T) {
	router := newPostgresMavenPublishRouter(t)
	const n = 8

	path := "/maven/com/acme/race/1.0.0/race-1.0.0.jar"
	paths := make([]string, n)
	bodies := make([][]byte, n)
	for i := range n {
		paths[i] = path
		bodies[i] = fmt.Appendf(nil, "bytes-from-deployer-%d", i)
	}

	created := 0
	for i, code := range racePuts(router, paths, bodies) {
		switch code {
		case http.StatusCreated:
			created++
		case http.StatusConflict:
		default:
			t.Fatalf("deployer %d: status = %d, want 201 or 409", i, code)
		}
	}
	if created != 1 {
		t.Fatalf("created = %d of %d, want exactly 1", created, n)
	}

	rec := doMavenRequest(router, http.MethodGet, path+".sha1", "cg_test", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf(".sha1 GET status = %d, body = %s", rec.Code, rec.Body.String())
	}
	wantSHA1 := rec.Body.String()

	rec = doMavenRequest(router, http.MethodGet, path, "cg_test", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("jar GET status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	sum := sha1.Sum(rec.Body.Bytes()) //nolint:gosec // see the crypto/sha1 import comment
	if got := hex.EncodeToString(sum[:]); got != wantSHA1 {
		t.Fatalf("served jar %q has sha1 %s, .sha1 says %s", rec.Body.String(), got, wantSHA1)
	}
}

// Parallel PUTs of different files of one new GA and version (Maven 3.9's
// parallelPut) must all succeed: the package and version rows are created
// with ON CONFLICT DO NOTHING, so the losers wait instead of failing.
func TestMavenDeploy_ConcurrentFilesOfNewVersion_AllDeployed(t *testing.T) {
	router := newPostgresMavenPublishRouter(t)
	const n = 8

	paths := make([]string, n)
	bodies := make([][]byte, n)
	for i := range n {
		paths[i] = fmt.Sprintf("/maven/com/acme/fresh/1.0.0/fresh-1.0.0-part%d.jar", i)
		bodies[i] = fmt.Appendf(nil, "part-%d", i)
	}
	for i, code := range racePuts(router, paths, bodies) {
		if code != http.StatusCreated {
			t.Fatalf("deployer %d: status = %d, want 201", i, code)
		}
	}
	for i := range n {
		rec := doMavenRequest(router, http.MethodGet, paths[i], "cg_test", nil)
		if rec.Code != http.StatusOK || rec.Body.String() != string(bodies[i]) {
			t.Fatalf("GET %s: status = %d, body = %q, want 200 %q", paths[i], rec.Code, rec.Body.String(), bodies[i])
		}
	}
}
