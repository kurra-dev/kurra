package npmhosted_test

import (
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth/authtest"
	catalogpg "github.com/kurra-dev/kurra/internal/catalog/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/npmhosted"
	npmpackagepg "github.com/kurra-dev/kurra/internal/npmpackage/postgres"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	reservationspg "github.com/kurra-dev/kurra/internal/reservations/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// newPostgresNpmPublishRouter is newPostgresNpmEnv's router.
func newPostgresNpmPublishRouter(t *testing.T) http.Handler {
	t.Helper()
	return api.NewRouter(newPostgresNpmEnv(t).deps)
}

// newPostgresNpmEnv is newNpmEnv backed by the real npmpackage/postgres
// store, so the unique index and the row lock arbitrate concurrent writes,
// with a new tenant (all the env's tokens belong to it) holding a real
// hosted registry. KURRA_TEST_DATABASE_URL unset self-skips.
func newPostgresNpmEnv(t *testing.T) *npmEnv {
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
	slug := "npm-race-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", slug)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}

	// A real hosted registry, so the package rows' foreign keys hold.
	registryStore := registriespg.New(database, "")
	hostedReg, err := registryStore.Create(ctx, registries.Registry{
		TenantID: tenant.ID, Ecosystem: ecosystem.NPM, Kind: registries.KindHosted, Slug: hostedSlug, DisplayName: "main",
	})
	if err != nil {
		t.Fatalf("create hosted registry: %v", err)
	}

	env := newNpmEnv(t)
	tokens := env.deps.Tokens.(*authtest.TokenStore)
	for token, p := range tokens.Principals() {
		p.TenantID = tenant.ID
		tokens.Set(token, p)
	}
	env.deps.RegistryResolver = registries.NewResolver(registryStore)
	env.deps.Registries = registryStore
	env.deps.NpmHosted.(*npmhosted.Handler).Store = npmpackagepg.New(database)
	env.registryID = hostedReg.ID
	env.tenantID = tenant.ID
	env.pgStore = npmpackagepg.New(database)

	// Strict mode is off unless a test turns it on, so the publish tests
	// need no reservations.
	off := false
	if _, err := registryStore.Update(ctx, tenant.ID, hostedReg.ID, registries.Update{StrictMode: &off}); err != nil {
		t.Fatalf("turn strict mode off: %v", err)
	}
	mirror, err := registryStore.Create(ctx, registries.Registry{
		TenantID: tenant.ID, Ecosystem: ecosystem.NPM, Kind: registries.KindMirror, Slug: mirrorSlug, DisplayName: "npmjs", UpstreamURL: env.upstream.URL,
	})
	if err != nil {
		t.Fatalf("create mirror registry: %v", err)
	}
	env.mirrorRegID = mirror.ID
	env.mirror = mirror
	env.wireNamespace(reservationspg.New(database), reservationspg.NewEverHosted(database), reservationspg.NewOverrides(database))
	env.prober.Cache = catalogpg.New(database)
	env.database = database
	return env
}

// TestNpmPublish_ConcurrentSameVersion_KeepsWinnersTarball checks
// concurrent publishes: of N racing publishes of one version with different
// bytes, exactly one wins, the rest get 409, and the served tarball is the
// winner's (its sha512 matches the packument's dist.integrity).
func TestNpmPublish_ConcurrentSameVersion_KeepsWinnersTarball(t *testing.T) {
	router := newPostgresNpmPublishRouter(t)
	const n = 8

	codes := make([]int, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			body := buildNpmPublishBody("race-pad", "1.0.0", fmt.Sprintf("bytes-from-publisher-%d", i))
			<-start
			codes[i] = doNpmRequest(router, http.MethodPut, "/npm/main/race-pad", "kurra_test", body).Code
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
			t.Fatalf("publisher %d: status = %d, want 201 or 409", i, code)
		}
	}
	if created != 1 {
		t.Fatalf("created = %d of %d, want exactly 1 (codes %v)", created, n, codes)
	}

	rec := doNpmRequest(router, http.MethodGet, "/npm/main/race-pad", "kurra_test", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("packument GET status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var doc struct {
		Versions map[string]struct {
			Dist struct {
				Integrity string `json:"integrity"`
			} `json:"dist"`
		} `json:"versions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("invalid packument JSON: %v", err)
	}
	want := doc.Versions["1.0.0"].Dist.Integrity

	rec = doNpmRequest(router, http.MethodGet, "/npm/main/race-pad/-/race-pad-1.0.0.tgz", "kurra_test", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("tarball GET status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	sum := sha512.Sum512(rec.Body.Bytes())
	if got := "sha512-" + base64.StdEncoding.EncodeToString(sum[:]); got != want {
		t.Fatalf("served tarball %q has integrity %s, packument says %s", rec.Body.String(), got, want)
	}
}
