package cargohosted_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cargohosted"
	cargopackagepg "github.com/kurra-dev/kurra/internal/cargopackage/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// newPostgresCargoPublishRouter is newCargoPublishTestDeps backed by the
// real cargopackage/postgres store, so the unique index arbitrates
// concurrent publishes. KURRA_TEST_DATABASE_URL unset self-skips.
func newPostgresCargoPublishRouter(t *testing.T) http.Handler {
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
	slug := "cargo-race-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", slug)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}

	deps := newCargoPublishTestDeps(t, true)
	deps.Tokens = &fakeTokenStore{
		validToken: "cg_test",
		principal:  auth.Principal{TenantID: tenant.ID, OrganizationID: organization.ID, Role: tenancy.RoleMember, RoleID: string(tenancy.RoleMember)},
	}
	deps.CargoHosted.(*cargohosted.Handler).Store = cargopackagepg.New(database)
	return api.NewRouter(deps)
}

// TestCargoPublish_ConcurrentSameVersion_KeepsWinnersCrate checks
// concurrent publishes: of N racing publishes of one version with different
// bytes, exactly one wins, the rest get 409, and the served .crate is the
// winner's (its sha256 matches the index line's cksum).
func TestCargoPublish_ConcurrentSameVersion_KeepsWinnersCrate(t *testing.T) {
	router := newPostgresCargoPublishRouter(t)
	const n = 8

	bodies := make([][]byte, n)
	for i := range n {
		bodies[i] = buildPublishBody(t, map[string]any{"name": "race-pad", "vers": "1.0.0"}, fmt.Appendf(nil, "bytes-from-publisher-%d", i))
	}

	codes := make([]int, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			codes[i] = doCargoRequest(router, http.MethodPut, "/cargo/api/v1/crates/new", "cg_test", bodies[i]).Code
		}()
	}
	close(start)
	wg.Wait()

	created := 0
	for i, code := range codes {
		switch code {
		case http.StatusOK:
			created++
		case http.StatusConflict:
		default:
			t.Fatalf("publisher %d: status = %d, want 200 or 409", i, code)
		}
	}
	if created != 1 {
		t.Fatalf("created = %d of %d, want exactly 1 (codes %v)", created, n, codes)
	}

	rec := doCargoRequest(router, http.MethodGet, "/cargo/ra/ce/race-pad", "cg_test", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("index GET status = %d, body = %s", rec.Code, rec.Body.String())
	}
	lines := strings.Split(strings.TrimSpace(rec.Body.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("index lines = %d, want 1: %s", len(lines), rec.Body.String())
	}
	var line struct {
		Cksum string `json:"cksum"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &line); err != nil {
		t.Fatalf("invalid index line JSON: %v", err)
	}

	rec = doCargoRequest(router, http.MethodGet, "/cargo/api/v1/crates/race-pad/1.0.0/download", "cg_test", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("download status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	sum := sha256.Sum256(rec.Body.Bytes())
	if got := hex.EncodeToString(sum[:]); got != line.Cksum {
		t.Fatalf("served crate %q has sha256 %s, index says %s", rec.Body.String(), got, line.Cksum)
	}
}
