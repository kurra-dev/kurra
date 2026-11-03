package quota

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/cache"
)

func dockerHubHeaders(remaining int, window time.Duration) http.Header {
	h := make(http.Header)
	windowSecs := strconv.Itoa(int(window.Seconds()))
	h.Set("RateLimit-Limit", "100;w="+windowSecs)
	h.Set("RateLimit-Remaining", strconv.Itoa(remaining)+";w="+windowSecs)
	return h
}

func TestAdapter_ObserveThenCheck_TranslatesSnapshotFields(t *testing.T) {
	a := Adapter{Store: NewMemStore()}
	key := "t1:registry-1.docker.io"

	a.Observe(context.Background(), key, dockerHubHeaders(0, time.Hour))

	snap, ok, err := a.Check(context.Background(), key)
	if err != nil || !ok {
		t.Fatalf("Check: ok=%v err=%v, want the Observe above to have recorded something", ok, err)
	}
	if !snap.Exhausted {
		t.Fatal("snap.Exhausted = false, want true (Remaining=0, ResetAt in the future)")
	}
	if snap.Limit != 100 {
		t.Fatalf("snap.Limit = %d, want 100 (from the reported headers)", snap.Limit)
	}
	if snap.Remaining != 0 {
		t.Fatalf("snap.Remaining = %d, want 0", snap.Remaining)
	}
}

func TestAdapter_Observe_IgnoresHeadersWithNoQuotaSignal(t *testing.T) {
	a := Adapter{Store: NewMemStore()}
	key := "t1:some-other-registry"

	a.Observe(context.Background(), key, http.Header{}) // no RateLimit-*/Retry-After

	if _, ok, err := a.Check(context.Background(), key); err != nil || ok {
		t.Fatalf("Check: ok=%v err=%v, want ok=false — nothing should have been recorded", ok, err)
	}
}

func TestAdapter_Check_NotYetExhausted(t *testing.T) {
	a := Adapter{Store: NewMemStore()}
	key := "t1:registry-1.docker.io"

	a.Observe(context.Background(), key, dockerHubHeaders(5, time.Hour))

	snap, ok, err := a.Check(context.Background(), key)
	if err != nil || !ok {
		t.Fatalf("Check: ok=%v err=%v", ok, err)
	}
	if snap.Exhausted {
		t.Fatal("snap.Exhausted = true, want false — Remaining=5")
	}
}

// plainStore is a Store that cannot count units out.
type plainStore struct{ m *MemStore }

func (p plainStore) Get(ctx context.Context, key string) (Quota, bool, error) {
	return p.m.Get(ctx, key)
}
func (p plainStore) Set(ctx context.Context, key string, q Quota) error { return p.m.Set(ctx, key, q) }

// Reservations count down over a Ledger and refuse at the last unit; over a
// plain Store they are refused only once an answer said none was left.
func TestAdapter_Reserve(t *testing.T) {
	ctx := context.Background()
	key := "dockerhub-quota:anonymous:docker.io"
	claim := cache.QuotaClaim{Tenant: "t1"}
	for _, tc := range []struct {
		name  string
		store Store
		want  int
	}{{"ledger", NewMemStore(), 2}, {"plain store", plainStore{NewMemStore()}, 5}} {
		a := Adapter{Store: tc.store}
		a.Observe(ctx, key, dockerHubHeaders(2, time.Hour))
		granted := 0
		for range 5 {
			if _, err := a.Reserve(ctx, key, claim); err == nil {
				granted++
			} else if exhausted, ok := errors.AsType[*cache.ErrUpstreamQuotaExhausted](err); !ok || !exhausted.Quota.Exhausted {
				t.Fatalf("%s: refusal %v, want an exhausted quota", tc.name, err)
			}
		}
		if granted != tc.want {
			t.Fatalf("%s: granted %d of 5, want %d", tc.name, granted, tc.want)
		}
		if err := a.Admit(ctx, key, claim); (err != nil) != (tc.want == 2) {
			t.Fatalf("%s: Admit = %v", tc.name, err)
		}
	}
}
