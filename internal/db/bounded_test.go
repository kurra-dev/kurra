package db_test

import (
	"context"
	"os"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/db"
)

// A statement that outlasts pgdriver's 10s default read timeout must still
// complete on the bounded pool.
func TestConnectBounded_AllowsLongStatements(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	if testing.Short() {
		t.Skip("sleeps past the driver's default read timeout")
	}
	database, err := db.ConnectBounded(context.Background(), dsn, 1)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if _, err := database.ExecContext(context.Background(), "SELECT pg_sleep(12)"); err != nil {
		t.Fatalf("12s statement failed: %v", err)
	}
}

func TestConnectPool_Limits(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()

	def, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = def.Close() })
	if got := def.DB.Stats().MaxOpenConnections; got != db.DefaultMaxOpenConns {
		t.Errorf("default max open = %d, want %d", got, db.DefaultMaxOpenConns)
	}

	small, err := db.ConnectPool(ctx, dsn, db.PoolConfig{MaxOpenConns: 2, MaxIdleConns: 8})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = small.Close() })
	if got := small.DB.Stats().MaxOpenConnections; got != 2 {
		t.Errorf("max open = %d, want 2", got)
	}

	// Idle connections up to the cap survive a burst, so none is dropped.
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := small.ExecContext(ctx, "SELECT pg_sleep(0.05)"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if s := small.DB.Stats(); s.OpenConnections != 2 || s.Idle != 2 || s.MaxIdleClosed != 0 {
		t.Errorf("after a burst: open %d, idle %d, idle-closed %d; want 2, 2, 0", s.OpenConnections, s.Idle, s.MaxIdleClosed)
	}
}

func TestConnectBounded_CapsConnections(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()

	small, err := db.ConnectBounded(ctx, dsn, 3)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = small.Close() })
	if got := small.DB.Stats().MaxOpenConnections; got != 3 {
		t.Errorf("max open = %d, want 3", got)
	}

	def, err := db.ConnectBounded(ctx, dsn, 0)
	if err != nil {
		t.Fatalf("connect default: %v", err)
	}
	t.Cleanup(func() { _ = def.Close() })
	if got := def.DB.Stats().MaxOpenConnections; got != db.DefaultBoundedPoolSize {
		t.Errorf("default max open = %d, want %d", got, db.DefaultBoundedPoolSize)
	}
}
