package postgres_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	authpg "github.com/kurra-dev/kurra/internal/auth/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/loadtest"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// benchWorkers are the client counts each verification benchmark runs at.
var benchWorkers = []int{1, 16, 64, 256}

// benchDistinctTokens is how many tokens the many-tokens case cycles through.
const benchDistinctTokens = 256

// uncountedKey marks a context whose statements queryCounter skips, such as
// a benchmark's background writes.
type uncountedKey struct{}

// queryCounter counts every statement a *bun.DB runs, except those run with
// an uncounted context.
type queryCounter struct{ n *loadtest.Counter }

func (q queryCounter) BeforeQuery(ctx context.Context, _ *bun.QueryEvent) context.Context {
	return ctx
}

func (q queryCounter) AfterQuery(ctx context.Context, _ *bun.QueryEvent) {
	if ctx.Value(uncountedKey{}) == nil {
		q.n.Add(1)
	}
}

// verifyBenchEnv is a tenant with one member whose tokens the benchmarks
// verify: a member-owned token takes the full lookup path.
type verifyBenchEnv struct {
	store    *authpg.Store
	rbac     *rbacpg.Store
	queries  *loadtest.Counter
	database *bun.DB
	tenantID string
	userID   string
	shared   string
	distinct []string
}

func newVerifyBenchEnv(b *testing.B) verifyBenchEnv {
	b.Helper()
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		b.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		b.Fatalf("connect: %v", err)
	}
	b.Cleanup(func() { _ = database.Close() })
	if err := db.Migrate(ctx, database); err != nil {
		b.Fatalf("migrate: %v", err)
	}

	rbacStore := rbacpg.New(database)
	tenancyStore := tenancypg.New(database, rbacStore)
	store := authpg.New(database, rbacStore)
	organization, err := orgpg.New(database).CreateOrganization(ctx, "Bench")
	if err != nil {
		b.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Bench", uniqueSlug("bench"))
	if err != nil {
		b.Fatalf("CreateTenant: %v", err)
	}
	user, err := tenancyStore.CreateUser(ctx, organization.ID, uniqueSlug("bench")+"@example.com")
	if err != nil {
		b.Fatalf("CreateUser: %v", err)
	}
	if _, err := tenancyStore.AddMembership(ctx, user.ID, tenant.ID, tenancy.RolePublisher); err != nil {
		b.Fatalf("AddMembership: %v", err)
	}

	mint := func(name string) string {
		tok, err := store.CreateToken(ctx, tenant.ID, name, tenancy.RolePublisher, user.ID)
		if err != nil {
			b.Fatalf("CreateToken: %v", err)
		}
		return tok.Plaintext
	}
	env := verifyBenchEnv{
		store: store, rbac: rbacStore, queries: new(loadtest.Counter), database: database,
		tenantID: tenant.ID, userID: user.ID, shared: mint("ci"),
	}
	for i := range benchDistinctTokens {
		env.distinct = append(env.distinct, mint(fmt.Sprintf("ci-%d", i)))
	}
	database.AddQueryHook(queryCounter{env.queries})
	return env
}

// runVerifyBench runs verify at every worker count, once with every client
// sharing one token (a CI fleet) and once cycling through distinct tokens.
func runVerifyBench(b *testing.B, env verifyBenchEnv, verify func(ctx context.Context, token string) error) {
	cases := []struct {
		name  string
		token func(i int64) string
	}{
		{"shared", func(int64) string { return env.shared }},
		{"distinct", func(i int64) string { return env.distinct[i%int64(len(env.distinct))] }},
	}
	for _, c := range cases {
		for _, workers := range benchWorkers {
			b.Run(fmt.Sprintf("%s/workers=%d", c.name, workers), func(b *testing.B) {
				var next atomic.Int64
				env.queries.Reset()
				loadtest.Run(b, workers, func(ctx context.Context) error {
					return verify(ctx, c.token(next.Add(1)))
				})
				env.queries.ReportPerOp(b, "db-queries/op")
			})
		}
	}
}

// BenchmarkVerifyToken measures token verification against Postgres.
func BenchmarkVerifyToken(b *testing.B) {
	env := newVerifyBenchEnv(b)
	runVerifyBench(b, env, func(ctx context.Context, token string) error {
		_, err := env.store.VerifyToken(ctx, token)
		return err
	})
}

// BenchmarkVerifyTokenHTTP measures a token-authenticated request through
// the instrumented store, the auth middleware and permission resolution.
func BenchmarkVerifyTokenHTTP(b *testing.B) {
	env := newVerifyBenchEnv(b)
	gin.SetMode(gin.TestMode)
	tokens := auth.NewInstrumentedTokenStore(env.store, tracenoop.NewTracerProvider(), nil)
	engine := gin.New()
	engine.GET("/ping", api.WithBasicAuth(tokens, api.NewPermissionResolver(env.rbac, nil)), func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})
	runVerifyBench(b, env, func(_ context.Context, token string) error {
		req := httptest.NewRequest(http.MethodGet, "/ping", nil)
		req.SetBasicAuth("x", token)
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		if rec.Code != http.StatusNoContent {
			return fmt.Errorf("status %d", rec.Code)
		}
		return nil
	})
}
