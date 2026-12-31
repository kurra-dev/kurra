package minage

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

const week = 7 * 24 * time.Hour

func TestEvaluate_FloorHoldsABackdatedVersion(t *testing.T) {
	now := testNow
	policy := tenancy.MinAgePolicy{Age: week, BlockUnknown: true, FirstSeenFloor: true}
	d := Evaluate(Input{Now: now, Policy: policy, ReleasedAt: now.Add(-30 * 24 * time.Hour), FirstSeen: now.Add(-time.Hour), Floor: true})
	if !d.Blocked || !d.Floored {
		t.Fatalf("got %+v, want blocked and floored", d)
	}
	if want := now.Add(-time.Hour).Add(week); !d.AvailableAt.Equal(want) {
		t.Fatalf("available at %v, want first seen + age = %v", d.AvailableAt, want)
	}
	if !strings.Contains(d.Reason, "policy requires 7 days") || !strings.Contains(d.Reason, "first seen here 1 hour ago") {
		t.Fatalf("reason = %q", d.Reason)
	}
	if !d.ReleasedAt.Equal(now.Add(-30 * 24 * time.Hour)) {
		t.Fatalf("ReleasedAt must stay the upstream's statement, got %v", d.ReleasedAt)
	}

	if d := Evaluate(Input{Now: now, Policy: policy, ReleasedAt: now.Add(-30 * 24 * time.Hour), FirstSeen: now.Add(-8 * 24 * time.Hour), Floor: true}); d.Blocked {
		t.Fatalf("a version first seen long enough ago must pass: %+v", d)
	}
}

func TestEvaluate_FloorIgnoredWhenNotSet(t *testing.T) {
	policy := tenancy.MinAgePolicy{Age: week, BlockUnknown: true}
	d := Evaluate(Input{Now: testNow, Policy: policy, ReleasedAt: testNow.Add(-30 * 24 * time.Hour), FirstSeen: testNow})
	if d.Blocked || d.Floored {
		t.Fatalf("got %+v, want the upstream's time alone to decide", d)
	}
}

func TestEvaluate_FloorNeverShortensTheWindow(t *testing.T) {
	released := testNow.Add(-time.Hour)
	d := Evaluate(Input{Now: testNow, Policy: tenancy.MinAgePolicy{Age: week}, ReleasedAt: released, FirstSeen: testNow.Add(-30 * 24 * time.Hour), Floor: true})
	if !d.Blocked || d.Floored || !d.AvailableAt.Equal(released.Add(week)) {
		t.Fatalf("got %+v, want the later upstream time to set the window", d)
	}
}

func TestEvaluate_UnrecordedOrFutureFirstSeenCountsFromNow(t *testing.T) {
	policy := tenancy.MinAgePolicy{Age: week}
	old := testNow.Add(-30 * 24 * time.Hour)
	for name, seen := range map[string]time.Time{"unrecorded": {}, "in the future": testNow.Add(48 * time.Hour)} {
		d := Evaluate(Input{Now: testNow, Policy: policy, ReleasedAt: old, FirstSeen: seen, Floor: true})
		if !d.Blocked || !d.AvailableAt.Equal(testNow.Add(week)) {
			t.Errorf("%s: got %+v, want blocked until now + age", name, d)
		}
	}
}

func TestEvaluate_FloorNeedsAStatedTime(t *testing.T) {
	d := Evaluate(Input{Now: testNow, Policy: tenancy.MinAgePolicy{Age: week, BlockUnknown: true}, FirstSeen: testNow, Floor: true})
	if !d.Blocked || d.Floored || !strings.Contains(d.Reason, "release time unknown") {
		t.Fatalf("got %+v, want the unknown rule", d)
	}
	if d := Evaluate(Input{Now: testNow, Policy: tenancy.MinAgePolicy{Age: week}, FirstSeen: testNow, Floor: true}); d.Blocked {
		t.Fatalf("an allowed unknown must stay allowed: %+v", d)
	}
}

func TestEvaluate_FloorStillWaived(t *testing.T) {
	in := Input{Now: testNow, Policy: tenancy.MinAgePolicy{Age: week, SecurityFixBypass: true}, ReleasedAt: testNow.Add(-30 * 24 * time.Hour), FirstSeen: testNow, Floor: true, FixesAdvisory: true}
	if d := Evaluate(in); d.Blocked || d.Waived == "" {
		t.Fatalf("got %+v, want waived", d)
	}
	in.FixesAdvisory, in.Exemption = false, Exemption{Exempt: true, Reason: "approved"}
	if d := Evaluate(in); d.Blocked || d.Waived != "approved" {
		t.Fatalf("got %+v, want exempt", d)
	}
}

// clock is a settable time source shared by a checker and its store.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock() *clock { return &clock{t: testNow} }

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func (c *clock) newChecker(settings map[string]any, store *memStore) *Checker {
	var s Store
	if store != nil {
		store.now = c.now
		s = store
	}
	ck := NewChecker(fakeSettings{settings: settings}, s)
	ck.Now = c.now
	return ck
}

// publisherTimer is a Go-like timer: the upstream states one version's time,
// and the publisher chose it.
func publisherTimer(version string, at time.Time) *fakeTimer {
	t := timerAt(version, at)
	t.authority = registry.TimeByPublisher
	return t
}

var backdated = testNow.Add(-400 * 24 * time.Hour)

func checkAt(t *testing.T, c *Checker, timer *fakeTimer) (blocked bool, err error) {
	t.Helper()
	return check(t, c, timer)
}

func TestChecker_PublisherTime_FirstFetchHeldThenAllowedAfterWindow(t *testing.T) {
	clk := newClock()
	c := clk.newChecker(sevenDays, newMemStore())
	timer := publisherTimer("v1.0.0", backdated)

	v, err := c.CheckAge(context.Background(), testPrincipal, testArtifact, timer)
	if err != nil || !v.Blocked || !v.Floored {
		t.Fatalf("got %+v, %v; a backdated first fetch must be held", v, err)
	}
	if !v.FirstSeenAt.Equal(testNow) || !v.AvailableAt.Equal(testNow.Add(week)) {
		t.Fatalf("first seen %v, available %v", v.FirstSeenAt, v.AvailableAt)
	}
	if !strings.Contains(v.Reason, "policy requires 7 days") {
		t.Fatalf("reason = %q", v.Reason)
	}

	clk.advance(week - time.Minute)
	if blocked, _ := checkAt(t, c, timer); !blocked {
		t.Fatal("still inside the window")
	}
	clk.advance(2 * time.Minute)
	if blocked, err := checkAt(t, c, timer); err != nil || blocked {
		t.Fatalf("blocked=%v err=%v; the window has passed", blocked, err)
	}
}

func TestChecker_RegistryTime_OldVersionAllowedImmediately(t *testing.T) {
	clk := newClock()
	for _, authority := range []registry.TimeAuthority{registry.TimeByRegistry, registry.TimeByRepository} {
		c := clk.newChecker(sevenDays, newMemStore())
		timer := timerAt("1.0.0", backdated)
		timer.authority = authority
		v, err := c.CheckAge(context.Background(), testPrincipal, testArtifact, timer)
		if err != nil || v.Blocked || v.Floored {
			t.Fatalf("authority %v: got %+v, %v; the registry's own time is trusted", authority, v, err)
		}
	}
}

func TestChecker_UnspecifiedAuthorityIsHeldLikeAPublisher(t *testing.T) {
	c := newClock().newChecker(sevenDays, newMemStore())
	timer := &unspecifiedTimer{fakeTimer: timerAt("1.0.0", backdated)}
	if v, err := c.CheckAge(context.Background(), testPrincipal, testArtifact, timer); err != nil || !v.Blocked {
		t.Fatalf("got %+v, %v; an adapter that declares nothing is held to the stricter rule", v, err)
	}
}

type unspecifiedTimer struct{ *fakeTimer }

func (unspecifiedTimer) Authority() registry.TimeAuthority { return registry.TimeUnspecified }

func TestChecker_FloorSurvivesRestartAndALaterUpstreamStatement(t *testing.T) {
	clk := newClock()
	store := newMemStore()
	if blocked, _ := checkAt(t, clk.newChecker(sevenDays, store), publisherTimer("v1.0.0", backdated)); !blocked {
		t.Fatal("first fetch must be held")
	}
	clk.advance(time.Hour)

	restarted := clk.newChecker(sevenDays, store)
	even := publisherTimer("v1.0.0", backdated.Add(-100*24*time.Hour))
	v, err := restarted.CheckAge(context.Background(), testPrincipal, testArtifact, even)
	if err != nil || !v.Blocked || !v.FirstSeenAt.Equal(testNow) {
		t.Fatalf("got %+v, %v; the stored first-seen time must survive a restart", v, err)
	}
	if even.calls.Load() != 0 {
		t.Fatal("a stored entry must not trigger an upstream read")
	}
}

func TestChecker_ConcurrentFirstSightKeepsTheEarliest(t *testing.T) {
	store := newMemStore()
	early, late := newClock(), newClock()
	late.advance(time.Hour)
	a, b := early.newChecker(sevenDays, store), late.newChecker(sevenDays, store)
	// The store's clock decides, whichever replica inserts first.
	store.now = early.now

	var wg sync.WaitGroup
	for _, c := range []*Checker{a, b, a, b} {
		wg.Go(func() { _, _ = check(t, c, publisherTimer("v1.0.0", backdated)) })
	}
	wg.Wait()

	k := Key{TenantID: "t1", RegistryID: "r1", Ecosystem: "npm", Name: "left-pad", Version: "v1.0.0"}
	e, ok, _ := store.Get(context.Background(), k)
	if !ok || !e.FirstSeen.Equal(testNow) {
		t.Fatalf("entry = %+v, %v; want the store's clock, once", e, ok)
	}
}

// fakeFirstContact answers from a table keyed by registry and version, and
// counts its calls.
type fakeFirstContact struct {
	mu    sync.Mutex
	at    map[string]time.Time
	err   error
	calls int
	arts  []registry.Artifact
}

func (f *fakeFirstContact) FirstCached(_ context.Context, _ string, art registry.Artifact) (time.Time, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.arts = append(f.arts, art)
	at, ok := f.at[art.RegistryID+"/"+art.Version]
	return at, ok, f.err
}

func TestChecker_FloorUsesCatalogSeedAndPersistsIt(t *testing.T) {
	clk := newClock()
	store := newMemStore()
	c := clk.newChecker(sevenDays, store)
	cachedAt := testNow.Add(-30 * 24 * time.Hour)
	fc := &fakeFirstContact{at: map[string]time.Time{"r1/v1.0.0": cachedAt}}
	c.FirstContact = fc
	art := testArtifact
	art.Version = "v1.0.0"

	v, err := c.CheckAge(context.Background(), testPrincipal, art, publisherTimer("v1.0.0", backdated))
	if err != nil || v.Blocked {
		t.Fatalf("got %+v, %v; a version cached long ago is grandfathered", v, err)
	}
	k := Key{TenantID: "t1", RegistryID: "r1", Ecosystem: "npm", Name: "left-pad", Version: "v1.0.0"}
	if e, _, _ := store.Get(context.Background(), k); !e.FirstSeen.Equal(cachedAt) {
		t.Fatalf("stored first seen = %v, want the lowered %v", e.FirstSeen, cachedAt)
	}
	for range 3 {
		_, _ = check(t, c, publisherTimer("v1.0.0", backdated))
	}
	if fc.calls != 1 {
		t.Fatalf("catalog asked %d times, want once", fc.calls)
	}
}

// A sibling the upstream lists is recorded as first seen now by the whole-map
// write; the seed still runs when it is later requested.
func TestChecker_SeedAppliesToSiblingRows(t *testing.T) {
	clk := newClock()
	store := newMemStore()
	c := clk.newChecker(sevenDays, store)
	fc := &fakeFirstContact{at: map[string]time.Time{"r1/v1.0.0": testNow.Add(-90 * 24 * time.Hour)}}
	c.FirstContact = fc
	siblings := &fakeTimer{version: "v2.0.0", authority: registry.TimeByPublisher, times: map[string]time.Time{"v1.0.0": backdated, "v2.0.0": backdated}}

	if blocked, _ := checkAt(t, c, siblings); !blocked {
		t.Fatal("v2.0.0 was never cached and must be held")
	}
	art := testArtifact
	art.Version = "v1.0.0"
	old := &fakeTimer{version: "v1.0.0", authority: registry.TimeByPublisher, err: errors.New("must be answered from the store")}
	v, err := c.CheckAge(context.Background(), testPrincipal, art, old)
	if err != nil || v.Blocked {
		t.Fatalf("got %+v, %v; the cached sibling must be grandfathered", v, err)
	}
}

func TestChecker_SeedIsRegistryScoped(t *testing.T) {
	c := newClock().newChecker(sevenDays, newMemStore())
	c.FirstContact = &fakeFirstContact{at: map[string]time.Time{"other-registry/v1.0.0": testNow.Add(-90 * 24 * time.Hour)}}
	art := testArtifact
	art.Version = "v1.0.0"
	if v, err := c.CheckAge(context.Background(), testPrincipal, art, publisherTimer("v1.0.0", backdated)); err != nil || !v.Blocked {
		t.Fatalf("got %+v, %v; another registry's cache must not grandfather this one", v, err)
	}
}

func TestChecker_SeedErrorStaysHeldAndIsRetried(t *testing.T) {
	c := newClock().newChecker(sevenDays, newMemStore())
	fc := &fakeFirstContact{err: errors.New("catalog down"), at: map[string]time.Time{"r1/v1.0.0": testNow.Add(-90 * 24 * time.Hour)}}
	c.FirstContact = fc
	art := testArtifact
	art.Version = "v1.0.0"
	if v, err := c.CheckAge(context.Background(), testPrincipal, art, publisherTimer("v1.0.0", backdated)); err != nil || !v.Blocked {
		t.Fatalf("got %+v, %v; a failed catalog read keeps the stricter value", v, err)
	}
	fc.mu.Lock()
	fc.err = nil
	fc.mu.Unlock()
	if v, _ := c.CheckAge(context.Background(), testPrincipal, art, publisherTimer("v1.0.0", backdated)); v.Blocked {
		t.Fatal("the seed must be retried once the catalog answers")
	}
}

func TestChecker_SeedNotFoundIsRemembered(t *testing.T) {
	c := newClock().newChecker(sevenDays, newMemStore())
	fc := &fakeFirstContact{}
	c.FirstContact = fc
	art := testArtifact
	art.Version = "v1.0.0"
	for range 4 {
		_, _ = c.CheckAge(context.Background(), testPrincipal, art, publisherTimer("v1.0.0", backdated))
	}
	if fc.calls != 1 {
		t.Fatalf("catalog asked %d times, want once", fc.calls)
	}
}

func TestChecker_SeedNeverRaisesTheFirstSeenTime(t *testing.T) {
	clk := newClock()
	store := newMemStore()
	c := clk.newChecker(sevenDays, store)
	c.FirstContact = &fakeFirstContact{at: map[string]time.Time{"r1/v1.0.0": testNow.Add(time.Hour)}}
	art := testArtifact
	art.Version = "v1.0.0"
	v, _ := c.CheckAge(context.Background(), testPrincipal, art, publisherTimer("v1.0.0", backdated))
	if !v.Blocked || !v.FirstSeenAt.Equal(testNow) {
		t.Fatalf("got %+v; a later catalog time must not move first-seen", v)
	}
}

func TestChecker_UnseededNotAskedWhenNotHeld(t *testing.T) {
	// A version the upstream itself says is recent is held by that statement;
	// the catalog cannot change the answer, so it is not asked.
	c := newClock().newChecker(sevenDays, newMemStore())
	fc := &fakeFirstContact{}
	c.FirstContact = fc
	art := testArtifact
	art.Version = "v1.0.0"
	_, _ = c.CheckAge(context.Background(), testPrincipal, art, publisherTimer("v1.0.0", testNow.Add(time.Hour)))
	if fc.calls != 0 {
		t.Fatalf("catalog asked %d times, want none", fc.calls)
	}
}

func TestChecker_StoreReadErrorFailsClosedForAFlooredEcosystem(t *testing.T) {
	store := newMemStore()
	store.getErr = errors.New("db down")
	c := newClock().newChecker(sevenDays, store)
	timer := publisherTimer("v1.0.0", backdated)
	if _, err := c.CheckAge(context.Background(), testPrincipal, testArtifact, timer); err == nil {
		t.Fatal("a store read error must be an error so the gateway refuses")
	}
	if timer.calls.Load() != 0 {
		t.Fatal("upstream must not be asked when the first-seen time cannot be read")
	}
	if len(c.memo.entries) != 0 {
		t.Fatal("nothing may be remembered")
	}
}

func TestChecker_FlooredWithNoStoreIsAnError(t *testing.T) {
	c := newClock().newChecker(sevenDays, nil)
	if _, err := c.CheckAge(context.Background(), testPrincipal, testArtifact, publisherTimer("v1.0.0", backdated)); err == nil {
		t.Fatal("a first-seen time kept only in memory would restart the window; it must be an error")
	}
	if blocked, err := check(t, c, timerAt("1.0.0", backdated)); err != nil || blocked {
		t.Fatalf("a registry-stated ecosystem needs no store: blocked=%v err=%v", blocked, err)
	}
}

func TestChecker_PutFailureIsNotMemoised(t *testing.T) {
	clk := newClock()
	store := newMemStore()
	store.putErr = errors.New("write failed")
	c := clk.newChecker(sevenDays, store)

	v, err := c.CheckAge(context.Background(), testPrincipal, testArtifact, publisherTimer("v1.0.0", backdated))
	if err != nil || !v.Blocked || !v.FirstSeenAt.Equal(testNow) {
		t.Fatalf("got %+v, %v; an unstored first-seen time counts from now", v, err)
	}
	if len(c.memo.entries) != 0 {
		t.Fatal("an unpersisted first-seen time must not be remembered")
	}

	clk.advance(time.Hour)
	store.putErr = nil
	v, _ = c.CheckAge(context.Background(), testPrincipal, testArtifact, publisherTimer("v1.0.0", backdated))
	if !v.Blocked || !v.FirstSeenAt.Equal(testNow.Add(time.Hour)) {
		t.Fatalf("got %+v; once the store is back the window starts from its time", v)
	}
	clk.advance(time.Hour)
	v, _ = c.CheckAge(context.Background(), testPrincipal, testArtifact, publisherTimer("v1.0.0", backdated))
	if !v.FirstSeenAt.Equal(testNow.Add(time.Hour)) {
		t.Fatalf("first seen = %v, want the persisted time", v.FirstSeenAt)
	}
}

func TestChecker_UnreadableAfterWriteIsNotMemoised(t *testing.T) {
	store := newMemStore()
	store.getErrAfterPut = errors.New("replica lag")
	c := newClock().newChecker(sevenDays, store)
	v, err := c.CheckAge(context.Background(), testPrincipal, testArtifact, publisherTimer("v1.0.0", backdated))
	if err != nil || !v.Blocked {
		t.Fatalf("got %+v, %v", v, err)
	}
	if len(c.memo.entries) != 0 {
		t.Fatal("a first-seen time the store could not confirm must not be remembered")
	}
}

func TestChecker_ExemptionSkipsFloorAndRecordsNothing(t *testing.T) {
	store := newMemStore()
	c := newClock().newChecker(sevenDays, store)
	c.Exemptions = fakeExemptions{ex: Exemption{Exempt: true, Reason: "approved"}}
	timer := publisherTimer("v1.0.0", backdated)
	if blocked, err := check(t, c, timer); err != nil || blocked {
		t.Fatalf("blocked=%v err=%v", blocked, err)
	}
	if timer.calls.Load() != 0 || store.puts != 0 {
		t.Fatalf("an exempt version records nothing: lookups=%d puts=%d", timer.calls.Load(), store.puts)
	}
}

func TestChecker_SecurityFixBypassStillWaivesAFlooredVersion(t *testing.T) {
	bypass := map[string]any{tenancy.MinAgeDaysKey: 7.0, tenancy.MinAgeSecurityFixBypassKey: "auto", tenancy.MinAgeFirstSeenKey: "enforce"}
	c := newClock().newChecker(bypass, newMemStore())
	c.Fixes = fakeFixes{fixes: true}
	if blocked, err := check(t, c, publisherTimer("v1.0.0", backdated)); err != nil || blocked {
		t.Fatalf("blocked=%v err=%v; a fix version passes", blocked, err)
	}
}

func TestChecker_SwitchOffStillRecordsFirstSeen(t *testing.T) {
	clk := newClock()
	store := newMemStore()
	off := map[string]any{tenancy.MinAgeDaysKey: 7.0, tenancy.MinAgeFirstSeenKey: "off"}
	timer := publisherTimer("v1.0.0", backdated)

	c := clk.newChecker(off, store)
	v, err := c.CheckAge(context.Background(), testPrincipal, testArtifact, timer)
	if err != nil || v.Blocked || v.Floored {
		t.Fatalf("got %+v, %v; observe mode lets the upstream's time decide", v, err)
	}
	if store.puts != 1 {
		t.Fatal("observe mode must still record first-seen")
	}

	clk.advance(3 * 24 * time.Hour)
	enforcing := clk.newChecker(sevenDays, store)
	v, _ = enforcing.CheckAge(context.Background(), testPrincipal, testArtifact, timer)
	if !v.Blocked || !v.FirstSeenAt.Equal(testNow) || !v.AvailableAt.Equal(testNow.Add(week)) {
		t.Fatalf("got %+v; the window must have been running since the first sight", v)
	}
	clk.advance(5 * 24 * time.Hour)
	if blocked, _ := checkAt(t, enforcing, timer); blocked {
		t.Fatal("allowed once the observed window has passed")
	}
}

func TestChecker_ForgetClearsMemoAndStore(t *testing.T) {
	clk := newClock()
	store := newMemStore()
	c := clk.newChecker(sevenDays, store)
	timer := publisherTimer("v1.0.0", backdated)
	if blocked, _ := checkAt(t, c, timer); !blocked {
		t.Fatal("first fetch must be held")
	}
	other := testArtifact
	other.RegistryID = "r2"
	if _, err := c.CheckAge(context.Background(), testPrincipal, other, publisherTimer("v1.0.0", backdated)); err != nil {
		t.Fatal(err)
	}

	clk.advance(2 * time.Hour)
	if err := c.Forget(context.Background(), "t1", "r1"); err != nil {
		t.Fatal(err)
	}
	v, err := c.CheckAge(context.Background(), testPrincipal, testArtifact, publisherTimer("v1.0.0", backdated))
	if err != nil || !v.Blocked || !v.FirstSeenAt.Equal(testNow.Add(2*time.Hour)) {
		t.Fatalf("got %+v, %v; the window must restart after a forget", v, err)
	}
	v, _ = c.CheckAge(context.Background(), testPrincipal, other, publisherTimer("v1.0.0", backdated))
	if !v.FirstSeenAt.Equal(testNow) {
		t.Fatalf("another registry's first seen = %v, must be untouched", v.FirstSeenAt)
	}
	if err := c.Forget(context.Background(), "t1", ""); err == nil {
		t.Fatal("forgetting no registry must be refused")
	}
}

func TestMemo_KnownEntriesExpire(t *testing.T) {
	clk := newClock()
	m := newMemo(10, time.Minute, 10*time.Minute, clk.now)
	k := Key{Name: "a"}
	m.put(k, observation{Entry: Entry{ReleasedAt: testNow, FirstSeen: testNow}})
	clk.advance(9 * time.Minute)
	if _, found := m.get(k); !found {
		t.Fatal("a known entry must live for its TTL")
	}
	clk.advance(2 * time.Minute)
	if _, found := m.get(k); found {
		t.Fatal("a known entry must expire so another replica's changes are seen")
	}
}

func TestAgeRule_NilForAFlooredEcosystemAndLiveInObserveMode(t *testing.T) {
	ctx := context.Background()
	timer := publisherTimer("v1", backdated)
	if r, err := newChecker(sevenDays, newMemStore()).AgeRule(ctx, testPrincipal, testArtifact, timer); r != nil || err != nil {
		t.Fatalf("a floored ecosystem is not marked from the upstream's time: %v, %v", r, err)
	}
	off := map[string]any{tenancy.MinAgeDaysKey: 7.0, tenancy.MinAgeFirstSeenKey: "off"}
	if r, err := newChecker(off, newMemStore()).AgeRule(ctx, testPrincipal, testArtifact, timer); r == nil || err != nil {
		t.Fatalf("observe mode marks from the upstream's time: %v, %v", r, err)
	}
}

func TestExplainAge_Floored(t *testing.T) {
	clk := newClock()
	store := newMemStore()
	c := clk.newChecker(sevenDays, store)
	ex, err := c.ExplainAge(context.Background(), testPrincipal, testArtifact, publisherTimer("v1.0.0", backdated))
	if err != nil {
		t.Fatal(err)
	}
	if ex.State != "blocked" || !ex.Floored || !ex.FirstSeenAt.Equal(testNow) || !ex.AvailableAt.Equal(testNow.Add(week)) {
		t.Fatalf("got %+v", ex)
	}
	if !ex.ReleasedAt.Equal(backdated) {
		t.Fatalf("ReleasedAt = %v, want the upstream's statement", ex.ReleasedAt)
	}

	clk.advance(week + time.Hour)
	ex, _ = c.ExplainAge(context.Background(), testPrincipal, testArtifact, publisherTimer("v1.0.0", backdated))
	if ex.State != "allowed" || !strings.Contains(ex.Reason, "first seen here") {
		t.Fatalf("got %+v", ex)
	}
}

func TestExplainAge_StoreErrorOnAFlooredEcosystemIsAnError(t *testing.T) {
	store := newMemStore()
	store.getErr = errors.New("db down")
	c := newClock().newChecker(sevenDays, store)
	if _, err := c.ExplainAge(context.Background(), auth.Principal{TenantID: "t1", OrganizationID: "o1"}, testArtifact, publisherTimer("v1.0.0", backdated)); err == nil {
		t.Fatal("the detail screen must not report a floored version as allowed when it cannot tell")
	}
}
