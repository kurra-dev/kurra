package quota

import (
	"context"
	"testing"
	"time"
)

func TestQuota_Exhausted(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name string
		q    Quota
		want bool
	}{
		{"remaining>0, window open", Quota{Remaining: 5, ResetAt: now.Add(time.Hour)}, false},
		{"remaining=0, window open", Quota{Remaining: 0, ResetAt: now.Add(time.Hour)}, true},
		{"remaining=0, window elapsed", Quota{Remaining: 0, ResetAt: now.Add(-time.Second)}, false},
		{"remaining>0, window elapsed", Quota{Remaining: 5, ResetAt: now.Add(-time.Second)}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.q.Exhausted(now); got != tc.want {
				t.Fatalf("Exhausted(now) = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestMemStore_RoundTrip(t *testing.T) {
	ctx := context.Background()
	m := NewMemStore()

	if _, ok, err := m.Get(ctx, "k"); err != nil || ok {
		t.Fatalf("Get before Set: ok=%v err=%v, want ok=false err=nil", ok, err)
	}

	want := Quota{Limit: 100, Remaining: 3, ObservedAt: time.Now()}
	if err := m.Set(ctx, "k", want); err != nil {
		t.Fatalf("Set: %v", err)
	}

	got, ok, err := m.Get(ctx, "k")
	if err != nil || !ok {
		t.Fatalf("Get after Set: ok=%v err=%v, want ok=true err=nil", ok, err)
	}
	if got != want {
		t.Fatalf("Get = %+v, want %+v", got, want)
	}
}

func TestMemStore_KeysAreIndependent(t *testing.T) {
	ctx := context.Background()
	m := NewMemStore()
	_ = m.Set(ctx, "tenant-a", Quota{Remaining: 1})
	_ = m.Set(ctx, "tenant-b", Quota{Remaining: 2})

	a, _, _ := m.Get(ctx, "tenant-a")
	b, _, _ := m.Get(ctx, "tenant-b")
	if a.Remaining != 1 || b.Remaining != 2 {
		t.Fatalf("got a.Remaining=%d b.Remaining=%d, want 1/2 — keys must not collide", a.Remaining, b.Remaining)
	}
}
