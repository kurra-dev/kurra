package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/netallowlist"
	"github.com/kurra-dev/kurra/internal/planlimit"
)

func TestAddEntry_ConcurrentCap(t *testing.T) {
	database, store, orgID := connectDB(t)
	database.SetMaxOpenConns(20)
	ctx := context.Background()

	for i := 0; i < netallowlist.MaxEntriesPerOrganization-1; i++ {
		if _, err := store.AddEntry(ctx, orgID, fmt.Sprintf("10.%d.0.0/16", i), "", ""); err != nil {
			t.Fatalf("preload %d: %v", i, err)
		}
	}

	const parallel = 10
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make([]error, parallel)
	for i := 0; i < parallel; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, errs[i] = store.AddEntry(ctx, orgID, fmt.Sprintf("172.16.%d.0/24", i), "", "")
		}()
	}
	close(start)
	wg.Wait()

	won := 0
	for _, err := range errs {
		var le *planlimit.Error
		switch {
		case err == nil:
			won++
		case errors.As(err, &le) && le.Limit == netallowlist.MaxEntriesPerOrganization:
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if won != 1 {
		t.Fatalf("%d adds won at one free slot, want 1 (%v)", won, errs)
	}
	entries, err := store.ListEntries(ctx, orgID)
	if err != nil || len(entries) != netallowlist.MaxEntriesPerOrganization {
		t.Fatalf("entries = %d, %v, want %d", len(entries), err, netallowlist.MaxEntriesPerOrganization)
	}
}

func TestAddEntry_DuplicatePrefixStillReported(t *testing.T) {
	_, store, orgID := connectDB(t)
	ctx := context.Background()
	if _, err := store.AddEntry(ctx, orgID, "10.9.0.0/16", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddEntry(ctx, orgID, "10.9.0.0/16", "", ""); !errors.Is(err, netallowlist.ErrPrefixTaken) {
		t.Fatalf("duplicate: %v, want ErrPrefixTaken", err)
	}
}
