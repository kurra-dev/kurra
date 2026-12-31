package minage

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

var testNow = time.Date(2026, 10, 7, 12, 0, 0, 0, time.UTC)

type fakeSettings struct {
	settings map[string]any
	err      error
}

func (f fakeSettings) EffectiveSettings(context.Context, string) (map[string]any, error) {
	return f.settings, f.err
}

// fakeTimer is the cache.ReleaseTimer a request would carry.
type fakeTimer struct {
	version string // empty: not covered
	times   map[string]time.Time
	err     error
	delay   time.Duration
	calls   atomic.Int32
	// perVersion makes ReleaseTimesFor answer for just the version asked,
	// like an upstream that states one version per read.
	perVersion bool
	// authority is who states the times; the zero value is a registry, so
	// a fixture that says nothing behaves like npm.
	authority registry.TimeAuthority
}

func (f *fakeTimer) Covered() bool           { return f.version != "" }
func (f *fakeTimer) Version() (string, bool) { return f.version, f.version != "" }

func (f *fakeTimer) Authority() registry.TimeAuthority {
	if f.authority == registry.TimeUnspecified {
		return registry.TimeByRegistry
	}
	return f.authority
}

func (f *fakeTimer) ReleaseTimes(ctx context.Context) (map[string]time.Time, error) {
	return f.ReleaseTimesFor(ctx, f.version)
}

func (f *fakeTimer) ReleaseTimesFor(_ context.Context, version string) (map[string]time.Time, error) {
	f.calls.Add(1)
	time.Sleep(f.delay)
	if f.perVersion {
		if at, ok := f.times[version]; ok {
			return map[string]time.Time{version: at}, f.err
		}
		return map[string]time.Time{}, f.err
	}
	return f.times, f.err
}

type fakeExemptions struct {
	ex  Exemption
	err error
}

func (f fakeExemptions) Exempt(context.Context, auth.Principal, registry.Artifact) (Exemption, error) {
	return f.ex, f.err
}

type fakeFixes struct {
	fixes bool
	err   error
}

func (f fakeFixes) FixesAdvisory(context.Context, registry.Artifact) (bool, error) {
	return f.fixes, f.err
}

// memStore is an in-memory Store that counts its calls. A row's first-seen
// time is the store's clock when it is first written, and only moves earlier.
type memStore struct {
	mu       sync.Mutex
	rows     map[Key]Entry
	now      func() time.Time
	gets     int
	puts     int
	lowers   int
	forgets  int
	getErr   error
	putErr   error
	lowerErr error
	// getErrAfterPut fails Get once a PutMany has succeeded, like a store
	// that accepts the write and then cannot be read back.
	getErrAfterPut error
}

func newMemStore() *memStore {
	return &memStore{rows: map[Key]Entry{}, now: func() time.Time { return testNow }}
}

func (s *memStore) Get(_ context.Context, k Key) (Entry, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gets++
	if s.getErr != nil {
		return Entry{}, false, s.getErr
	}
	if s.getErrAfterPut != nil && s.puts > 0 {
		return Entry{}, false, s.getErrAfterPut
	}
	e, ok := s.rows[k]
	return e, ok, nil
}

func (s *memStore) PutMany(_ context.Context, k Key, times map[string]time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.puts++
	if s.putErr != nil {
		return s.putErr
	}
	for v, t := range times {
		kk := k
		kk.Version = v
		e, ok := s.rows[kk]
		if !ok {
			e.FirstSeen = s.now()
		}
		e.ReleasedAt = t
		s.rows[kk] = e
	}
	return nil
}

func (s *memStore) LowerFirstSeen(_ context.Context, k Key, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lowers++
	if s.lowerErr != nil {
		return s.lowerErr
	}
	if e, ok := s.rows[k]; ok && at.Before(e.FirstSeen) {
		e.FirstSeen = at
		s.rows[k] = e
	}
	return nil
}

func (s *memStore) Forget(_ context.Context, tenantID, registryID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forgets++
	for k := range s.rows {
		if k.TenantID == tenantID && k.RegistryID == registryID {
			delete(s.rows, k)
		}
	}
	return nil
}

func newChecker(settings map[string]any, store Store) *Checker {
	c := NewChecker(fakeSettings{settings: settings}, store)
	c.Now = func() time.Time { return testNow }
	return c
}

var (
	testPrincipal = auth.Principal{TenantID: "t1", OrganizationID: "o1"}
	testArtifact  = registry.Artifact{Ecosystem: "npm", Name: "left-pad", RegistryID: "r1"}
	// sevenDays is the strictest seven-day policy: no security-fix bypass,
	// and a publisher-stated time also counted from first sight.
	sevenDays = map[string]any{tenancy.MinAgeDaysKey: 7.0, tenancy.MinAgeSecurityFixBypassKey: "off", tenancy.MinAgeFirstSeenKey: "enforce"}
	noPolicy  = map[string]any{tenancy.MinAgeDaysKey: 0.0}
)

func timerAt(version string, at time.Time) *fakeTimer {
	return &fakeTimer{version: version, times: map[string]time.Time{version: at}}
}

func check(t *testing.T, c *Checker, timer *fakeTimer) (blocked bool, err error) {
	t.Helper()
	v, err := c.CheckAge(context.Background(), testPrincipal, testArtifact, timer)
	return v.Blocked, err
}

func TestChecker_BlocksTooNew(t *testing.T) {
	released := testNow.Add(-24 * time.Hour)
	v, err := newChecker(sevenDays, nil).CheckAge(context.Background(), testPrincipal, testArtifact, timerAt("1.3.0", released))
	if err != nil || !v.Blocked {
		t.Fatalf("got %+v, %v; want blocked", v, err)
	}
	if !v.AvailableAt.Equal(released.Add(7 * 24 * time.Hour)) {
		t.Fatalf("available at %v", v.AvailableAt)
	}
}

func TestChecker_AllowsOldEnough(t *testing.T) {
	if blocked, err := check(t, newChecker(sevenDays, nil), timerAt("1.3.0", testNow.Add(-30*24*time.Hour))); err != nil || blocked {
		t.Fatalf("blocked=%v err=%v; want allowed", blocked, err)
	}
}

func TestChecker_NotCovered_NoLookup(t *testing.T) {
	timer := &fakeTimer{times: map[string]time.Time{"x": testNow}}
	if blocked, err := check(t, newChecker(sevenDays, nil), timer); err != nil || blocked || timer.calls.Load() != 0 {
		t.Fatalf("an uncovered artifact must pass untouched: blocked=%v err=%v lookups=%d", blocked, err, timer.calls.Load())
	}
}

func TestChecker_NoPolicy_NoLookup(t *testing.T) {
	timer := timerAt("1.3.0", testNow)
	if blocked, err := check(t, newChecker(noPolicy, nil), timer); err != nil || blocked || timer.calls.Load() != 0 {
		t.Fatalf("no policy: blocked=%v err=%v lookups=%d", blocked, err, timer.calls.Load())
	}
}

func TestChecker_UnknownReleaseTime(t *testing.T) {
	cases := map[string]*fakeTimer{
		"upstream names no time": {version: "1.3.0", times: map[string]time.Time{"9.9.9": testNow}},
		"lookup failed":          {version: "1.3.0", err: errors.New("upstream down")},
	}
	for name, timer := range cases {
		t.Run(name, func(t *testing.T) {
			if blocked, _ := check(t, newChecker(sevenDays, nil), timer); !blocked {
				t.Fatal("unknown must block by default")
			}
			allow := map[string]any{tenancy.MinAgeDaysKey: 7.0, tenancy.MinAgeUnknownActionKey: "allow"}
			if blocked, _ := check(t, newChecker(allow, nil), timer); blocked {
				t.Fatal("unknown must pass when the policy allows it")
			}
		})
	}
}

func TestChecker_Errors(t *testing.T) {
	c := newChecker(sevenDays, nil)
	c.Settings = fakeSettings{err: errors.New("settings down")}
	if _, err := check(t, c, timerAt("1", testNow)); err == nil {
		t.Fatal("settings error must surface")
	}
	c = newChecker(sevenDays, nil)
	c.Exemptions = fakeExemptions{err: errors.New("exemption store down")}
	if _, err := check(t, c, timerAt("1", testNow)); err == nil {
		t.Fatal("exemption error must surface")
	}
}

func TestChecker_ExemptionWaivesAndSkipsLookup(t *testing.T) {
	timer := timerAt("1.3.0", testNow)
	c := newChecker(sevenDays, nil)
	c.Exemptions = fakeExemptions{ex: Exemption{Exempt: true, Reason: "approved"}}
	if blocked, err := check(t, c, timer); err != nil || blocked || timer.calls.Load() != 0 {
		t.Fatalf("exempt: blocked=%v err=%v lookups=%d", blocked, err, timer.calls.Load())
	}
}

func TestChecker_SecurityFixBypass(t *testing.T) {
	bypass := map[string]any{tenancy.MinAgeDaysKey: 7.0, tenancy.MinAgeSecurityFixBypassKey: "auto"}

	c := newChecker(bypass, nil)
	c.Fixes = fakeFixes{fixes: true}
	if blocked, _ := check(t, c, timerAt("1.3.0", testNow)); blocked {
		t.Fatal("a fix version must pass when the bypass is on")
	}
	c = newChecker(sevenDays, nil)
	c.Fixes = fakeFixes{fixes: true}
	if blocked, _ := check(t, c, timerAt("1.3.0", testNow)); !blocked {
		t.Fatal("a fix version must still block when the bypass is off")
	}
	c = newChecker(bypass, nil)
	c.Fixes = fakeFixes{err: errors.New("osv down")}
	if blocked, _ := check(t, c, timerAt("1.3.0", testNow)); !blocked {
		t.Fatal("a failed fix lookup must not bypass")
	}
}

// One upstream read answers the package: later versions come from memory.
func TestChecker_LooksUpOncePerVersion(t *testing.T) {
	timer := &fakeTimer{version: "1.3.0", times: map[string]time.Time{"1.3.0": testNow.Add(-30 * 24 * time.Hour)}}
	c := newChecker(sevenDays, newMemStore())
	for range 3 {
		if blocked, err := check(t, c, timer); err != nil || blocked {
			t.Fatalf("blocked=%v err=%v", blocked, err)
		}
	}
	if n := timer.calls.Load(); n != 1 {
		t.Fatalf("upstream read %d times, want 1", n)
	}
}

func TestChecker_StoreServesAcrossRestarts(t *testing.T) {
	store := newMemStore()
	first := timerAt("1.3.0", testNow.Add(-30*24*time.Hour))
	if _, err := check(t, newChecker(sevenDays, store), first); err != nil {
		t.Fatal(err)
	}
	if store.puts != 1 {
		t.Fatalf("store written %d times, want 1", store.puts)
	}

	restarted := &fakeTimer{version: "1.3.0", err: errors.New("must not be asked")}
	if blocked, err := check(t, newChecker(sevenDays, store), restarted); err != nil || blocked {
		t.Fatalf("blocked=%v err=%v; the stored time should answer", blocked, err)
	}
	if restarted.calls.Load() != 0 {
		t.Fatal("a stored time must not trigger an upstream read")
	}
}

func TestChecker_StoreFailureFallsBackToUpstream(t *testing.T) {
	store := newMemStore()
	store.getErr, store.putErr = errors.New("db down"), errors.New("db down")
	timer := timerAt("1.3.0", testNow.Add(-30*24*time.Hour))
	if blocked, err := check(t, newChecker(sevenDays, store), timer); err != nil || blocked {
		t.Fatalf("blocked=%v err=%v; a store outage must not decide the verdict", blocked, err)
	}
}

func TestChecker_StoreIsScopedByTenantAndRegistry(t *testing.T) {
	store := newMemStore()
	timer := timerAt("1.3.0", testNow.Add(-30*24*time.Hour))
	if _, err := check(t, newChecker(sevenDays, store), timer); err != nil {
		t.Fatal(err)
	}
	other := auth.Principal{TenantID: "t2", OrganizationID: "o1"}
	fresh := &fakeTimer{version: "1.3.0", err: errors.New("asked")}
	v, _ := newChecker(sevenDays, store).CheckAge(context.Background(), other, testArtifact, fresh)
	if fresh.calls.Load() != 1 || !v.Blocked {
		t.Fatalf("another tenant must not reuse a time: lookups=%d blocked=%v", fresh.calls.Load(), v.Blocked)
	}
}

func TestChecker_ConcurrentRequestsShareOneLookup(t *testing.T) {
	timer := &fakeTimer{version: "1.3.0", times: map[string]time.Time{"1.3.0": testNow.Add(-30 * 24 * time.Hour)}, delay: 50 * time.Millisecond}
	c := newChecker(sevenDays, nil)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { _, _ = check(t, c, timer) })
	}
	wg.Wait()
	if n := timer.calls.Load(); n != 1 {
		t.Fatalf("upstream read %d times, want 1", n)
	}
}

// An adapter that answers one version per read (Go) must not have a
// concurrent request for another version coalesced onto the wrong answer.
func TestChecker_ConcurrentDifferentVersionsEachGetTheirOwnAnswer(t *testing.T) {
	old := testNow.Add(-30 * 24 * time.Hour)
	c := newChecker(sevenDays, nil)
	var wg sync.WaitGroup
	var blocked atomic.Int32
	for _, v := range []string{"v1.0.0", "v1.1.0", "v1.2.0", "v1.3.0"} {
		wg.Go(func() {
			timer := &fakeTimer{version: v, times: map[string]time.Time{v: old}, delay: 30 * time.Millisecond, perVersion: true}
			if b, _ := check(t, c, timer); b {
				blocked.Add(1)
			}
		})
	}
	wg.Wait()
	if n := blocked.Load(); n != 0 {
		t.Fatalf("%d old versions were blocked as unknown", n)
	}
}

func TestChecker_UnknownIsRememberedBrieflyThenRetried(t *testing.T) {
	now := testNow
	timer := &fakeTimer{version: "1.3.0", times: map[string]time.Time{}}
	c := newChecker(sevenDays, nil)
	c.Now = func() time.Time { return now }
	c.memo.now = c.Now

	for range 3 {
		_, _ = check(t, c, timer)
	}
	if n := timer.calls.Load(); n != 1 {
		t.Fatalf("an unknown answer should be remembered: %d reads", n)
	}
	now = now.Add(2 * memoUnknownTTL)
	_, _ = check(t, c, timer)
	if n := timer.calls.Load(); n != 2 {
		t.Fatalf("an expired unknown should be retried: %d reads", n)
	}
}

func TestMemo_BoundedEviction(t *testing.T) {
	m := newMemo(10, time.Minute, time.Hour, func() time.Time { return testNow })
	for i := range 50 {
		m.put(Key{Name: string(rune('a' + i))}, observation{Entry: Entry{ReleasedAt: testNow}})
	}
	if len(m.entries) > 10 {
		t.Fatalf("memo holds %d entries, cap is 10", len(m.entries))
	}
}
