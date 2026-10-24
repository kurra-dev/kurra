package db_test

import (
	"context"
	"os"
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
