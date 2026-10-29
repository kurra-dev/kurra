package postgres_test

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/loadtest"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	"github.com/kurra-dev/kurra/internal/usage"
	usagepg "github.com/kurra-dev/kurra/internal/usage/postgres"
)

// queryCounter is a bun.QueryHook that counts every statement run.
type queryCounter struct{ loadtest.Counter }

func (q *queryCounter) BeforeQuery(ctx context.Context, _ *bun.QueryEvent) context.Context {
	return ctx
}

func (q *queryCounter) AfterQuery(context.Context, *bun.QueryEvent) { q.Add(1) }

// newRecorder returns what the request path records usage through, and a
// finish func that writes anything it still holds.
func newRecorder(_ *testing.B, database *bun.DB) (usage.Recorder, func()) {
	batcher := usage.NewBatcher(usagepg.New(database), usage.DefaultFlushInterval)
	batcher.Start()
	return batcher, func() { batcher.Close(context.Background()) }
}

// BenchmarkUsageRecord is the cost a served response pays to be metered: one
// tenant's hot row, and records spread over many tenants.
func BenchmarkUsageRecord(b *testing.B) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		b.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		b.Fatalf("connect: %v", err)
	}
	b.Cleanup(func() { database.Close() })
	// A shared dev database: stay well under its connection limit.
	database.SetMaxOpenConns(32)
	database.SetMaxIdleConns(32)
	if err := db.Migrate(ctx, database); err != nil {
		b.Fatalf("migrate: %v", err)
	}

	organization, err := orgpg.New(database).CreateOrganization(ctx, "Bench")
	if err != nil {
		b.Fatalf("CreateOrganization: %v", err)
	}
	tenancyStore := tenancypg.New(database, rbacpg.New(database))
	const tenants = 64
	ids := make([]string, tenants)
	stamp := strconv.FormatInt(time.Now().UnixNano(), 36)
	for i := range ids {
		tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Bench", fmt.Sprintf("bench-%s-%d", stamp, i))
		if err != nil {
			b.Fatalf("CreateTenant: %v", err)
		}
		ids[i] = tenant.ID
	}

	queries := &queryCounter{}
	database.AddQueryHook(queries)

	for _, shape := range []struct {
		name    string
		tenants []string
	}{
		{"hot-row", ids[:1]},
		{"many-tenants", ids},
	} {
		for _, workers := range []int{1, 16, 64, 256} {
			b.Run(fmt.Sprintf("%s/workers=%d", shape.name, workers), func(b *testing.B) {
				rec, finish := newRecorder(b, database)
				var next atomic.Int64
				queries.Reset()
				loadtest.Run(b, workers, func(ctx context.Context) error {
					i := next.Add(1)
					return rec.RecordRequest(ctx, shape.tenants[int(i)%len(shape.tenants)], "npm", 1024, i%2 == 0)
				})
				finish()
				queries.ReportPerOp(b, "db-queries/op")
			})
		}
	}
}
