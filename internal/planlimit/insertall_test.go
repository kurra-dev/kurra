package planlimit

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/uptrace/bun"
)

func insertRow(table, scope string) func(ctx context.Context, tx bun.Tx) error {
	return func(ctx context.Context, tx bun.Tx) error {
		_, err := tx.NewRaw("INSERT INTO "+table+" (scope) VALUES (?)", scope).Exec(ctx)
		return err
	}
}

// both is a write that must fit the wide ceiling (every row in the table's
// "wide" scope) and the narrow one (the "narrow" scope).
func both(table string, wide, narrow int) []Counted {
	return []Counted{
		{Claim: Claim{Resource: DeploymentTenants, Scope: "wide", Limit: wide}, Count: countIn(table, "wide")},
		{Claim: Claim{Resource: Tenants, Scope: "narrow", Limit: narrow}, Count: countIn(table, "narrow")},
	}
}

func TestInsertAll_RefusesWhenEitherCeilingIsFull(t *testing.T) {
	database := connect(t)
	table := scratch(t, database)
	ctx := context.Background()
	for range 2 {
		if _, err := database.ExecContext(ctx, "INSERT INTO "+table+" (scope) VALUES ('narrow')"); err != nil {
			t.Fatal(err)
		}
	}

	// The narrow ceiling is full: refused, and nothing is written.
	var le *Error
	if err := InsertAll(ctx, database, both(table, 5, 2), insertRow(table, "wide")); !errors.As(err, &le) || le.Resource != Tenants || le.Used != 2 || le.Limit != 2 {
		t.Fatalf("narrow full: %v, want *Error{tenants, 2 of 2}", err)
	}
	if n := countScope(t, database, table, "wide"); n != 0 {
		t.Fatalf("a refused write left %d rows", n)
	}

	// Room in both: written.
	if err := InsertAll(ctx, database, both(table, 1, 3), insertRow(table, "wide")); err != nil {
		t.Fatalf("with room: %v", err)
	}

	// The wide ceiling is now full, and is checked first.
	if err := InsertAll(ctx, database, both(table, 1, 2), insertRow(table, "wide")); !errors.As(err, &le) || le.Resource != DeploymentTenants || le.Used != 1 || le.Limit != 1 {
		t.Fatalf("wide full: %v, want *Error{deployment_tenants, 1 of 1}", err)
	}

	// 0 is unlimited.
	if err := InsertAll(ctx, database, both(table, 0, 0), insertRow(table, "wide")); err != nil {
		t.Fatalf("unlimited: %v", err)
	}
}

func TestInsertAll_AdmitsExactlyLimit(t *testing.T) {
	database := connect(t)
	table := scratch(t, database)
	ctx := context.Background()

	const workers, limit = 20, 4
	var wg sync.WaitGroup
	var ok, full atomic.Int32
	start := make(chan struct{})
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			err := InsertAll(ctx, database, both(table, limit, 0), insertRow(table, "wide"))
			var le *Error
			switch {
			case err == nil:
				ok.Add(1)
			case errors.As(err, &le):
				full.Add(1)
			default:
				t.Errorf("InsertAll: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if ok.Load() != limit || full.Load() != workers-limit {
		t.Fatalf("ok=%d full=%d, want %d and %d", ok.Load(), full.Load(), limit, workers-limit)
	}
	if n := countScope(t, database, table, "wide"); n != limit {
		t.Fatalf("rows=%d, want %d", n, limit)
	}
}
