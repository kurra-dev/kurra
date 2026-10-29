package db_test

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/loadtest"
)

// BenchmarkConnectPool runs short queries on the request pool from many
// clients at once: an unbounded pool opens and drops connections under a
// burst, a bounded one queues on the connections it keeps.
func BenchmarkConnectPool(b *testing.B) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		b.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	database, err := db.Connect(context.Background(), dsn)
	if err != nil {
		b.Fatalf("connect: %v", err)
	}
	b.Cleanup(func() { _ = database.Close() })
	for _, workers := range []int{64, 256} {
		b.Run(fmt.Sprintf("workers=%d", workers), func(b *testing.B) {
			before := database.DB.Stats()
			loadtest.Run(b, workers, func(ctx context.Context) error {
				var n int
				return database.NewRaw("SELECT 1").Scan(ctx, &n)
			})
			after := database.DB.Stats()
			b.ReportMetric(float64(after.MaxIdleClosed-before.MaxIdleClosed)/float64(b.N), "conns-dropped/op")
			b.ReportMetric(float64(after.OpenConnections), "open-conns")
		})
	}
}
