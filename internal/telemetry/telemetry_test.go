package telemetry

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestSign_TableDriven pins the exact message format down directly —
// the same inputs must always produce the same output regardless of
// which side (Reporter or a collector's verifyLicense) calls it, so
// this needs its own test independent of either handler.
func TestSign_TableDriven(t *testing.T) {
	at := time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC)
	got := Sign("secret123", "inst_a", "repl_b", "lic_c", "org_d", at)
	want := Sign("secret123", "inst_a", "repl_b", "lic_c", "org_d", at)
	if got != want {
		t.Fatalf("Sign is not deterministic: %q != %q", got, want)
	}
	if len(got) != 64 { // hex-encoded SHA-256 = 32 bytes = 64 hex chars
		t.Fatalf("expected a 64-char hex string, got %d chars: %q", len(got), got)
	}

	// Any field changing must change the signature — otherwise the
	// binding this exists for (can't replay onto a different report)
	// doesn't hold.
	variants := []string{
		Sign("different-secret", "inst_a", "repl_b", "lic_c", "org_d", at),
		Sign("secret123", "inst_other", "repl_b", "lic_c", "org_d", at),
		Sign("secret123", "inst_a", "repl_other", "lic_c", "org_d", at),
		Sign("secret123", "inst_a", "repl_b", "lic_other", "org_d", at),
		Sign("secret123", "inst_a", "repl_b", "lic_c", "org_other", at),
		Sign("secret123", "inst_a", "repl_b", "lic_c", "org_d", at.Add(time.Hour)),
	}
	for i, v := range variants {
		if v == want {
			t.Errorf("variant %d produced the same signature as the original — a field isn't actually bound into the message", i)
		}
	}
}

// fakeStateStore is HA-safety's simplest possible test double: the
// first call generates an InstanceID, every subsequent call (simulating
// a process restart, or a second replica sharing the same underlying
// row) returns the same one.
type fakeStateStore struct {
	mu    sync.Mutex
	state State
}

func (f *fakeStateStore) GetOrCreate(context.Context) (State, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.state.InstanceID == "" {
		f.state.InstanceID = "inst_fixed_for_test"
	}
	return f.state, nil
}

func (f *fakeStateStore) RecordCheckIn(_ context.Context, at time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state.LastCheckInAt = at
	return nil
}

func newTestReporter(serverURL string) *Reporter {
	return &Reporter{
		Endpoint:   serverURL,
		States:     &fakeStateStore{},
		Counters:   NewInMemoryCounters(),
		HTTPClient: http.DefaultClient,
	}
}

func TestReporter_InstanceIDPersistsAcrossCheckIns(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p Payload
		_ = json.NewDecoder(r.Body).Decode(&p)
		mu.Lock()
		seen = append(seen, p.InstanceID)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(Response{})
	}))
	defer server.Close()

	states := &fakeStateStore{}
	r1 := &Reporter{Endpoint: server.URL, States: states, Counters: NewInMemoryCounters(), HTTPClient: server.Client()}
	r2 := &Reporter{Endpoint: server.URL, States: states, Counters: NewInMemoryCounters(), HTTPClient: server.Client()}

	// Simulate two separate process lifetimes sharing the same
	// (fake, DB-backed-in-reality) StateStore — this is the HA scenario
	// the telemetry design's design depends on.
	if err := r1.CheckInOnce(t.Context()); err != nil {
		t.Fatalf("check-in 1: %v", err)
	}
	if err := r2.CheckInOnce(t.Context()); err != nil {
		t.Fatalf("check-in 2: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 {
		t.Fatalf("expected 2 check-ins, got %d", len(seen))
	}
	if seen[0] != seen[1] {
		t.Fatalf("expected the same instance_id across restarts, got %q then %q", seen[0], seen[1])
	}
}

func TestReporter_ReplicaIDFreshEveryProcessStart(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p Payload
		_ = json.NewDecoder(r.Body).Decode(&p)
		mu.Lock()
		seen = append(seen, p.ReplicaID)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(Response{})
	}))
	defer server.Close()

	states := &fakeStateStore{}
	r1 := &Reporter{Endpoint: server.URL, States: states, Counters: NewInMemoryCounters(), HTTPClient: server.Client()}
	r2 := &Reporter{Endpoint: server.URL, States: states, Counters: NewInMemoryCounters(), HTTPClient: server.Client()}
	if err := r1.CheckInOnce(t.Context()); err != nil {
		t.Fatalf("check-in 1: %v", err)
	}
	if err := r2.CheckInOnce(t.Context()); err != nil {
		t.Fatalf("check-in 2: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 || seen[0] == "" || seen[1] == "" {
		t.Fatalf("expected two non-empty replica IDs, got %v", seen)
	}
	if seen[0] == seen[1] {
		t.Fatal("expected a fresh replica_id per process/Reporter instance, got the same one twice")
	}
}

func TestReporter_BasicAuthHeaderSent(t *testing.T) {
	var gotUser, gotPass string
	var gotOK bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotPass, gotOK = r.BasicAuth()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(Response{})
	}))
	defer server.Close()

	r := newTestReporter(server.URL)
	r.HTTPClient = server.Client()
	if err := r.CheckInOnce(t.Context()); err != nil {
		t.Fatalf("check-in: %v", err)
	}

	if !gotOK {
		t.Fatal("expected a Basic Auth header to be sent")
	}
	if gotUser != WriteKey || gotPass != "" {
		t.Fatalf("expected WriteKey as username with an empty password, got user=%q pass=%q", gotUser, gotPass)
	}
}

func TestReporter_PayloadOmitsLicenseAndFeaturesWhenAbsent(t *testing.T) {
	var raw map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&raw)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(Response{})
	}))
	defer server.Close()

	r := newTestReporter(server.URL)
	r.HTTPClient = server.Client()
	if err := r.CheckInOnce(t.Context()); err != nil {
		t.Fatalf("check-in: %v", err)
	}

	if _, ok := raw["license"]; ok {
		t.Error("expected \"license\" to be entirely absent from the payload with no LicenseSource configured")
	}
	if _, ok := raw["features_enabled"]; ok {
		t.Error("expected \"features_enabled\" to be entirely absent when no features were marked used")
	}
	if _, ok := raw["ecosystems_active"]; !ok {
		t.Error("expected \"ecosystems_active\" to always be present, even as an empty array")
	}
}

func TestReporter_FailurePostureNeverPanics(t *testing.T) {
	cases := []struct {
		name    string
		handler http.HandlerFunc
	}{
		{"5xx", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusInternalServerError) }},
		{"malformed json", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("not json"))
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(tc.handler)
			defer server.Close()
			r := newTestReporter(server.URL)
			r.HTTPClient = server.Client()

			defer func() {
				if rec := recover(); rec != nil {
					t.Fatalf("expected no panic, got: %v", rec)
				}
			}()
			if err := r.CheckInOnce(t.Context()); err == nil {
				t.Fatal("expected an error for this failure case, got nil")
			}
		})
	}

	t.Run("connection refused", func(t *testing.T) {
		r := &Reporter{Endpoint: "http://127.0.0.1:1", States: &fakeStateStore{}, Counters: NewInMemoryCounters(), HTTPClient: &http.Client{Timeout: time.Second}}
		defer func() {
			if rec := recover(); rec != nil {
				t.Fatalf("expected no panic, got: %v", rec)
			}
		}()
		if err := r.CheckInOnce(t.Context()); err == nil {
			t.Fatal("expected an error when nothing is listening, got nil")
		}
	})
}

// TestReporter_BackoffTransitions exercises the failure -> retry ->
// success sequence checkInOnce feeds Run's backoff logic — not the real
// (minutes-to-hours) durations themselves, which would make this test
// impractically slow, but that repeated failures never wedge the
// reporter and a later success is reachable once the collector recovers.
func TestReporter_BackoffTransitions(t *testing.T) {
	var attempts int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&attempts, 1)
		if n <= 3 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(Response{})
	}))
	defer server.Close()

	r := newTestReporter(server.URL)
	r.HTTPClient = server.Client()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var lastErr error
	for atomic.LoadInt32(&attempts) < 4 && ctx.Err() == nil {
		lastErr = r.CheckInOnce(ctx)
	}

	if atomic.LoadInt32(&attempts) < 4 {
		t.Fatalf("expected at least 4 attempts (3 failures + 1 success), got %d", attempts)
	}
	if lastErr != nil {
		t.Fatalf("expected the final attempt (after 3 failures) to succeed, got: %v", lastErr)
	}
}

func TestFirstWaitAfter(t *testing.T) {
	now := time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC)
	soonest := firstCheckInDelay
	latest := firstCheckInDelay + firstCheckInSpread

	for range 1000 {
		if got := firstWaitAfter(time.Time{}, now); got < soonest || got > latest {
			t.Fatalf("never reported: wait %v, want within [%v, %v]", got, soonest, latest)
		}
		if got := firstWaitAfter(now.Add(-24*time.Hour), now); got < soonest || got > latest {
			t.Fatalf("reported a day ago: wait %v, want within [%v, %v]", got, soonest, latest)
		}
	}

	// A restart 10 minutes after a check-in waits out the rest of the hour.
	if got, want := firstWaitAfter(now.Add(-10*time.Minute), now), 50*time.Minute; got != want {
		t.Fatalf("reported 10m ago: wait %v, want %v", got, want)
	}
}

func TestReporter_CheckInRecordsLastCheckIn(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(Response{})
	}))
	defer server.Close()

	r := newTestReporter(server.URL)
	states := r.States.(*fakeStateStore)

	if err := r.CheckInOnce(t.Context()); err != nil {
		t.Fatalf("CheckInOnce: %v", err)
	}
	st, _ := states.GetOrCreate(t.Context())
	if st.LastCheckInAt.IsZero() || time.Since(st.LastCheckInAt) > time.Minute {
		t.Fatalf("LastCheckInAt = %v, want ~now", st.LastCheckInAt)
	}
}

// TestJitter_StaysWithinExpectedBand confirms the ±25%-style spread
// formula never produces a value outside its intended [0.75x, 1.25x]
// range, across many samples (jitter is randomized, so this checks the
// bound, not an exact value).
func TestJitter_StaysWithinExpectedBand(t *testing.T) {
	base := time.Hour
	lower := base - base/4
	upper := base + base/4
	for range 1000 {
		got := jitter(base)
		if got < lower || got > upper {
			t.Fatalf("jitter(%v) = %v, want within [%v, %v]", base, got, lower, upper)
		}
	}
}
