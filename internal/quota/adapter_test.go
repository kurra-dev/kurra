package quota

import (
	"context"
	"net/http"
	"strconv"
	"testing"
	"time"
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
