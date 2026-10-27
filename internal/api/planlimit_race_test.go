package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/entitlement"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

func racePG(t *testing.T) (*orgpg.Store, *tenancypg.Store, *registriespg.Store) {
	t.Helper()
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	database.SetMaxOpenConns(40)
	t.Cleanup(func() { database.Close() })
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatal(err)
	}
	return orgpg.New(database), tenancypg.New(database, rbacpg.New(database)), registriespg.New(database, registries.BaseDomain("registry.example.com"))
}

const (
	raceParallel   = 10
	raceIterations = 100
)

// Concurrent creates against a limit of one admit exactly one.
func TestPlanLimit_TenantCreateRace(t *testing.T) {
	orgs, tens, _ := racePG(t)
	ctx := context.Background()
	store := rbactest.NewStore()
	over := 0
	for it := 0; it < raceIterations; it++ {
		o, err := orgs.CreateOrganization(ctx, fmt.Sprintf("race-%d", it))
		if err != nil {
			t.Fatal(err)
		}
		deps := Deps{Org: orgs, Tenancy: tens, RBAC: store, Entitlement: &fakeEntitlementChecker{limits: entitlement.Limits{MaxTenants: 1}}}
		p := orgOwner(t, store, "")
		p.OrganizationID = o.ID

		var wg sync.WaitGroup
		start := make(chan struct{})
		codes := make([]int, raceParallel)
		for i := 0; i < raceParallel; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				req := httptest.NewRequest(http.MethodPost, "/x", adminJSONBody(map[string]any{"name": fmt.Sprintf("t%d", i), "slug": fmt.Sprintf("race-%d-%d-%d", it, i, os.Getpid())}))
				req.Header.Set("Content-Type", "application/json")
				c.Request = req
				c.Params = gin.Params{{Key: "org_id", Value: o.ID}}
				c.Set(principalContextKey, p)
				<-start
				createOrgTenantHandler(deps)(c)
				codes[i] = rec.Code
			}(i)
		}
		close(start)
		wg.Wait()
		created := 0
		for _, code := range codes {
			if code == http.StatusCreated {
				created++
			}
		}
		if created != 1 {
			over++
			t.Logf("iteration %d: %d tenants created with max_tenants=1 (codes %v)", it, created, codes)
		}
	}
	if over > 0 {
		t.Errorf("over-limit in %d/%d iterations", over, raceIterations)
	}
}

// Concurrent mirror creates against a limit of one admit exactly one.
func TestPlanLimit_MirrorCreateRace(t *testing.T) {
	orgs, tens, regs := racePG(t)
	ctx := context.Background()
	store := rbactest.NewStore()
	over := 0
	for it := 0; it < raceIterations; it++ {
		o, err := orgs.CreateOrganization(ctx, fmt.Sprintf("mrace-%d", it))
		if err != nil {
			t.Fatal(err)
		}
		tn, err := tens.CreateTenant(ctx, o.ID, "Team", fmt.Sprintf("mrace-%d-%d", it, os.Getpid()))
		if err != nil {
			t.Fatal(err)
		}
		deps := Deps{Org: orgs, Tenancy: tens, Registries: regs, RBAC: store, Entitlement: &fakeEntitlementChecker{limits: entitlement.Limits{MaxMirrors: 1}}}
		p := orgOwner(t, store, tn.ID)
		p.OrganizationID = o.ID

		var wg sync.WaitGroup
		start := make(chan struct{})
		codes := make([]int, raceParallel)
		for i := 0; i < raceParallel; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				req := httptest.NewRequest(http.MethodPost, "/x", adminJSONBody(map[string]any{
					"ecosystem": "npm", "kind": "mirror", "slug": fmt.Sprintf("m%d", i), "upstream_url": publicUpstream,
				}))
				req.Header.Set("Content-Type", "application/json")
				c.Request = req
				c.Params = gin.Params{{Key: "tenant_id", Value: tn.ID}}
				c.Set(principalContextKey, p)
				<-start
				createRegistryHandler(deps)(c)
				codes[i] = rec.Code
			}(i)
		}
		close(start)
		wg.Wait()
		created := 0
		for _, code := range codes {
			if code == http.StatusCreated {
				created++
			}
		}
		if created != 1 {
			over++
			t.Logf("iteration %d: %d mirrors created with max_upstreams=1 (codes %v)", it, created, codes)
		}
	}
	if over > 0 {
		t.Errorf("over-limit in %d/%d iterations", over, raceIterations)
	}
}
