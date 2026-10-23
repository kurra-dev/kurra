package usagetest_test

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/usage"
	"github.com/kurra-dev/kurra/internal/usage/usagetest"
)

func TestStore_RecordsRequestsAndRedirectsInOrder(t *testing.T) {
	ctx := context.Background()
	s := &usagetest.Store{}
	if err := s.RecordRequest(ctx, "t1", "npm", 10, true); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordRedirect(ctx, "t1", "go", 20, false); err != nil {
		t.Fatal(err)
	}
	want := []usagetest.Metered{
		{Ecosystem: "npm", Bytes: 10},
		{Ecosystem: "go", Bytes: 20, Redirected: true},
	}
	if got := s.Calls(); !slices.Equal(got, want) {
		t.Fatalf("Calls = %+v, want %+v", got, want)
	}
}

func TestStore_CallsIsACopyAndResetClears(t *testing.T) {
	ctx := context.Background()
	s := &usagetest.Store{}
	_ = s.RecordRequest(ctx, "t1", "npm", 1, false)
	got := s.Calls()
	got[0].Bytes = 99
	if s.Calls()[0].Bytes != 1 {
		t.Fatal("mutating the returned slice changed the store")
	}
	s.Reset()
	if n := len(s.Calls()); n != 0 {
		t.Fatalf("after Reset: %d records", n)
	}
}

func TestStore_TenantUsageIsEmpty(t *testing.T) {
	var r usage.Reader = &usagetest.Store{}
	if c, err := r.TenantUsage(context.Background(), "t1"); err != nil || len(c) != 0 {
		t.Fatalf("TenantUsage = %v, %v", c, err)
	}
}

func TestStore_ConcurrentRecording(t *testing.T) {
	s := &usagetest.Store{}
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(3)
		go func() { defer wg.Done(); _ = s.RecordRequest(context.Background(), "t", "npm", 1, true) }()
		go func() { defer wg.Done(); _ = s.RecordRedirect(context.Background(), "t", "npm", 1, true) }()
		go func() { defer wg.Done(); _ = s.Calls() }()
	}
	wg.Wait()
	if n := len(s.Calls()); n != 32 {
		t.Fatalf("recorded %d, want 32", n)
	}
}
