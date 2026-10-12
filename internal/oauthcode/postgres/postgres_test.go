package postgres_test

import (
	"context"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/db"
	oauthcodepg "github.com/kurra-dev/kurra/internal/oauthcode/postgres"
)

func TestConsume_OnceAcrossConcurrentCallers(t *testing.T) {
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

	// Two stores over one database stand in for two replicas.
	a, b := oauthcodepg.New(database), oauthcodepg.New(database)
	nonce := fmt.Sprintf("nonce-%d", time.Now().UnixNano())
	exp := time.Now().Add(time.Minute)

	var wins atomic.Int32
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s := a
			if i%2 == 1 {
				s = b
			}
			first, err := s.Consume(ctx, nonce, exp)
			if err != nil {
				t.Errorf("consume: %v", err)
				return
			}
			if first {
				wins.Add(1)
			}
		}()
	}
	wg.Wait()
	if got := wins.Load(); got != 1 {
		t.Fatalf("first redemptions = %d, want 1", got)
	}
}
