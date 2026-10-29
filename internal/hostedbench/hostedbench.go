// Package hostedbench is the fixture of the hosted-registry document
// benchmarks and the tests that compare documents across changes: a fresh
// tenant in a migrated database, hosted registries seeded in bulk with SQL,
// and a loop that serves one document to concurrent clients through gin.
package hostedbench

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/loadtest"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// Sizes are the registry sizes the benchmarks seed, and Workers the client
// counts each size is served to.
var (
	Sizes   = []int{100, 1_000, 10_000}
	Workers = []int{1, 16}
)

// Fixture is a tenant of its own in a migrated database. Queries counts the
// statements run on DB.
type Fixture struct {
	DB       *bun.DB
	Queries  *loadtest.Counter
	TenantID string
	regs     *registriespg.Store
	suffix   string
}

// New connects, migrates and creates the tenant, which is deleted with
// everything seeded in it when tb ends. An unset KURRA_TEST_DATABASE_URL
// skips.
func New(tb testing.TB) *Fixture {
	tb.Helper()
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		tb.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		tb.Fatalf("connect: %v", err)
	}
	tb.Cleanup(func() { _ = database.Close() })
	if err := db.Migrate(ctx, database); err != nil {
		tb.Fatalf("migrate: %v", err)
	}
	organization, err := orgpg.New(database).CreateOrganization(ctx, "Bench")
	if err != nil {
		tb.Fatalf("CreateOrganization: %v", err)
	}
	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Bench", "hosted-bench-"+suffix)
	if err != nil {
		tb.Fatalf("CreateTenant: %v", err)
	}
	tb.Cleanup(func() {
		if _, err := database.ExecContext(context.Background(), "DELETE FROM tenants WHERE id = ?", tenant.ID); err != nil {
			tb.Logf("removing the bench tenant: %v", err)
		}
	})
	f := &Fixture{DB: database, Queries: new(loadtest.Counter), TenantID: tenant.ID, regs: registriespg.New(database, "bench.test"), suffix: suffix}
	database.AddQueryHook(queryCounter{f.Queries})
	return f
}

// Registry creates a hosted registry of eco, out of strict mode. The slug
// gets a suffix of the fixture's, so hostnames do not collide across runs.
func (f *Fixture) Registry(tb testing.TB, eco ecosystem.Ecosystem, slug string, settings map[string]any) registries.Registry {
	tb.Helper()
	off := false
	slug += "-" + f.suffix
	r, err := f.regs.Create(context.Background(), registries.Registry{
		TenantID: f.TenantID, Ecosystem: eco, Kind: registries.KindHosted, Slug: slug, DisplayName: slug,
		StrictMode: &off, Settings: settings,
	})
	if err != nil {
		tb.Fatalf("create registry %s: %v", slug, err)
	}
	return r
}

// Exec runs one seeding statement.
func (f *Fixture) Exec(tb testing.TB, query string, args ...any) {
	tb.Helper()
	if _, err := f.DB.NewRaw(query, args...).Exec(context.Background()); err != nil {
		tb.Fatalf("seed: %v\n%s", err, query)
	}
}

type queryCounter struct{ n *loadtest.Counter }

func (q queryCounter) BeforeQuery(ctx context.Context, _ *bun.QueryEvent) context.Context {
	return ctx
}

func (q queryCounter) AfterQuery(context.Context, *bun.QueryEvent) { q.n.Add(1) }

// Router mounts serve on every path of a gin engine, the way the API's
// routes reach a hosted handler once the registry is resolved.
func Router(serve gin.HandlerFunc) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.NoRoute(serve)
	return r
}

// Get sends one GET of target to h and returns the status and body.
func Get(h http.Handler, target string, header http.Header) (int, http.Header, []byte) {
	req, _ := http.NewRequest(http.MethodGet, target, nil)
	for k, vs := range header {
		req.Header[k] = vs
	}
	w := &recorder{header: http.Header{}, keep: true}
	h.ServeHTTP(w, req)
	return w.status(), w.header, w.body
}

// Serve runs b as a load test of GET target against h at workers clients
// and reports, beyond loadtest.Run's metrics, the database statements per
// request (db-queries/op) and the size of the response (resp-bytes). A
// response other than 200 counts as an error.
func Serve(b *testing.B, f *Fixture, workers int, h http.Handler, target string) {
	b.Helper()
	status, _, body := Get(h, target, nil)
	if status != http.StatusOK {
		b.Fatalf("GET %s = %d: %.200s", target, status, body)
	}
	b.ReportAllocs()
	f.Queries.Reset()
	loadtest.Run(b, workers, func(context.Context) error {
		req, _ := http.NewRequest(http.MethodGet, target, nil)
		w := &recorder{header: http.Header{}}
		h.ServeHTTP(w, req)
		if w.status() != http.StatusOK {
			return fmt.Errorf("status %d", w.status())
		}
		return nil
	})
	f.Queries.ReportPerOp(b, "db-queries/op")
	b.ReportMetric(float64(len(body)), "resp-bytes")
}

// Transcript is the status, the validators and Link, and the body of a GET of
// each target in turn, as one document for Golden.
func Transcript(h http.Handler, targets ...string) []byte {
	var buf bytes.Buffer
	for _, target := range targets {
		status, header, body := Get(h, target, nil)
		fmt.Fprintf(&buf, "== GET %s\n%d\n", target, status)
		for _, k := range []string{"Content-Type", "ETag", "Link"} {
			if v := header.Get(k); v != "" {
				fmt.Fprintf(&buf, "%s: %s\n", k, v)
			}
		}
		buf.Write(body)
		buf.WriteString("\n")
	}
	return buf.Bytes()
}

var updateGolden = flag.Bool("update-golden", false, "rewrite the golden documents instead of comparing with them")

// Golden compares got with the file at path, or writes it there when the
// test runs with -update-golden. The files hold what a document looked like
// before a change to how it is built, so the change shows as a diff.
func Golden(tb testing.TB, path string, got []byte) {
	tb.Helper()
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			tb.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			tb.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		tb.Fatalf("read golden file: %v (run with -update-golden to create it)", err)
	}
	if bytes.Equal(got, want) {
		return
	}
	gotLines, wantLines := strings.Split(string(got), "\n"), strings.Split(string(want), "\n")
	for i := range max(len(gotLines), len(wantLines)) {
		var g, w string
		if i < len(gotLines) {
			g = gotLines[i]
		}
		if i < len(wantLines) {
			w = wantLines[i]
		}
		if g != w {
			tb.Fatalf("%s differs at line %d:\n got: %.300s\nwant: %.300s", path, i+1, g, w)
		}
	}
}

// recorder is a ResponseWriter that keeps the body only when asked to, so a
// load test measures the handler rather than the copy.
type recorder struct {
	header http.Header
	code   int
	keep   bool
	body   []byte
}

func (w *recorder) Header() http.Header { return w.header }

func (w *recorder) WriteHeader(code int) {
	if w.code == 0 {
		w.code = code
	}
}

func (w *recorder) Write(p []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	if w.keep {
		w.body = append(w.body, p...)
	}
	return len(p), nil
}

func (w *recorder) WriteString(s string) (int, error) { return w.Write([]byte(s)) }

func (w *recorder) ReadFrom(r io.Reader) (int64, error) {
	if w.keep {
		return io.Copy(writerOnly{w}, r)
	}
	w.WriteHeader(http.StatusOK)
	return io.Copy(io.Discard, r)
}

func (w *recorder) status() int {
	if w.code == 0 {
		return http.StatusOK
	}
	return w.code
}

type writerOnly struct{ io.Writer }
