package api

import (
	"context"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/entitlement"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// A name that was verified once keeps being skippable: updateRegistryHostname
// reads the registry's hosts, and a name on that list is switched to without
// any DNS check. If the name is released between that read and the store call,
// the store claims it again and stamps it verified though nothing was checked.
// Here DNS stops pointing at the registry, then a PATCH to the held name races
// the release of it.
func TestSecaudit_HeldShortcutReclaimsReleasedNameWithoutProof(t *testing.T) {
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
	orgs := orgpg.New(database)
	tens := tenancypg.New(database, rbacpg.New(database))
	const baseDomain = "registry.example.com"
	regs := registriespg.New(database, registries.BaseDomain(baseDomain), registriespg.WithVerifiedHostnames())
	rb := rbactest.NewStore()

	iterations := 200
	reclaimed, patchOK, releaseOK, bothOK := 0, 0, 0, 0
	for it := 0; it < iterations; it++ {
		o, err := orgs.CreateOrganization(ctx, fmt.Sprintf("hrace-%d-%d", os.Getpid(), it))
		if err != nil {
			t.Fatal(err)
		}
		tn, err := tens.CreateTenant(ctx, o.ID, "Team", fmt.Sprintf("hrace-%d-%d", os.Getpid(), it))
		if err != nil {
			t.Fatal(err)
		}
		slug := fmt.Sprintf("hr%d-%d", os.Getpid(), it)
		reg, err := regs.Create(ctx, registries.Registry{TenantID: tn.ID, Ecosystem: ecosystem.Docker, Kind: registries.KindMirror,
			UpstreamURL: publicUpstream, Slug: slug, DisplayName: slug})
		if err != nil {
			t.Fatalf("create registry: %v", err)
		}
		platform := slug + "." + baseDomain
		host := fmt.Sprintf("docker.victim%d-%d.com", os.Getpid(), it)

		v := &fakeHostnameVerifier{records: map[string]string{host: platform}}
		deps := Deps{
			Registries: regs, RegistryHostnames: regs, RBAC: rb,
			RegistryBaseDomain: baseDomain, BaseURL: "https://console.example.com",
			Ceilings:               entitlement.DefaultCeilings,
			RegistryHostnameVerify: hostnameVerifyCNAME, RegistryHostnameVerifier: v,
			Entitlement: &fakeEntitlementChecker{limits: entitlement.Limits{}},
		}
		p := orgOwner(t, rb, tn.ID)
		p.OrganizationID = o.ID

		patch := func(h string) int {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			req := httptest.NewRequest(http.MethodPatch, "/x", adminJSONBody(map[string]any{"hostname": h, "confirm_hostname_change": h}))
			req.Header.Set("Content-Type", "application/json")
			c.Request = req
			c.Params = gin.Params{{Key: "tenant_id", Value: tn.ID}, {Key: "registry_id", Value: reg.ID}}
			c.Set(principalContextKey, p)
			updateRegistryHandler(deps)(c)
			return rec.Code
		}
		release := func(h string) int {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			req := httptest.NewRequest(http.MethodDelete, "/x?confirm="+h, nil)
			c.Request = req
			c.Params = gin.Params{{Key: "tenant_id", Value: tn.ID}, {Key: "hostname", Value: h}}
			c.Set(principalContextKey, p)
			releaseRegistryHostnameHandler(deps)(c)
			return rec.Code
		}

		// Legitimately claim the name (DNS points at the registry), then go
		// back to the platform host so the name is held but not primary.
		if code := patch(host); code != http.StatusOK {
			t.Fatalf("legit claim: %d", code)
		}
		if code := patch(platform); code != http.StatusOK {
			t.Fatalf("back to platform: %d", code)
		}
		// The domain changes hands: DNS no longer points at this registry.
		v.mu.Lock()
		delete(v.records, host)
		v.mu.Unlock()
		verifiedBefore := time.Now()

		var wg sync.WaitGroup
		start := make(chan struct{})
		var pc, rc int
		wg.Add(2)
		go func() { defer wg.Done(); <-start; pc = patch(host) }()
		go func() {
			defer wg.Done()
			<-start
			time.Sleep(time.Duration(rand.Intn(4000)) * time.Microsecond)
			rc = release(host)
		}()
		close(start)
		wg.Wait()
		if pc == http.StatusOK {
			patchOK++
		}
		// The handler's c.Status(204) is not flushed by a test context, so a
		// release that worked shows as 200 here.
		releaseWorked := rc == http.StatusNoContent || rc == http.StatusOK
		if releaseWorked {
			releaseOK++
		}
		if pc == http.StatusOK && releaseWorked {
			bothOK++
		}
		dnsChecksAfterFlip := 0
		for _, call := range v.calls() {
			if call == tn.ID+"/"+host+"->"+platform {
				dnsChecksAfterFlip++
			}
		}

		// The name's DNS is gone. Is it held with a fresh verified stamp?
		hosts, err := regs.ListHostnames(ctx, tn.ID, reg.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range hosts {
			if h.Hostname == host && h.VerifiedAt != nil && h.VerifiedAt.After(verifiedBefore) {
				reclaimed++
				t.Logf("iteration %d: %s re-claimed after its DNS went away (patch=%d release=%d, primary=%v, DNS checks made in total=%d (the legit claim is 1), verified_at=%s)", it, host, pc, rc, h.Primary, dnsChecksAfterFlip, h.VerifiedAt.Format(time.RFC3339Nano))
			}
		}
	}
	t.Logf("%d iterations: patch 200 in %d, release 204 in %d, both in %d; name held with a fresh verified stamp but no DNS proof in %d", iterations, patchOK, releaseOK, bothOK, reclaimed)
	if reclaimed > 0 {
		t.Errorf("a released name was re-claimed with a verified stamp and no DNS check in %d/%d iterations", reclaimed, iterations)
	}
}
