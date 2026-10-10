package signature

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

type fakeSource struct {
	signed       registry.SignedVersion
	signedErr    error
	keys         []registry.SigningKey
	keysErr      error
	keysExpected bool
	releasedAt   time.Time

	keyFetches  atomic.Int32
	releasedAsk atomic.Int32
}

func (f *fakeSource) Signed(context.Context) (registry.SignedVersion, error) {
	return f.signed, f.signedErr
}

func (f *fakeSource) Keys(context.Context) ([]registry.SigningKey, error) {
	f.keyFetches.Add(1)
	return f.keys, f.keysErr
}

func (f *fakeSource) KeysExpected() bool { return f.keysExpected }

func (f *fakeSource) ReleasedAt(context.Context) (time.Time, bool) {
	f.releasedAsk.Add(1)
	return f.releasedAt, !f.releasedAt.IsZero()
}

// memStore is a Store held in memory.
type memStore struct {
	mu      sync.Mutex
	records map[string]Record
	keys    map[string][]registry.SigningKey
	keyAt   map[string]time.Time
	keyPuts int
	getErr  error
}

func newMemStore() *memStore {
	return &memStore{records: map[string]Record{}, keys: map[string][]registry.SigningKey{}, keyAt: map[string]time.Time{}}
}

func (m *memStore) Get(_ context.Context, tenantID, key string) (Record, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.records[tenantID+key]
	return r, ok, m.getErr
}

func (m *memStore) Put(_ context.Context, tenantID, key string, r Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.records[tenantID+key] = r
	return nil
}

func (m *memStore) GetAttestation(_ context.Context, tenantID, key string) (Record, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.records["att"+tenantID+key]
	return r, ok, nil
}

func (m *memStore) PutAttestation(_ context.Context, tenantID, key string, r Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.records["att"+tenantID+key] = r
	return nil
}

func (m *memStore) Keys(_ context.Context, tenantID, registryID string) ([]registry.SigningKey, time.Time, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k, ok := m.keys[tenantID+registryID]
	return k, m.keyAt[tenantID+registryID], ok, nil
}

func (m *memStore) PutKeys(_ context.Context, tenantID, registryID string, keys []registry.SigningKey, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.keys[tenantID+registryID] = keys
	m.keyAt[tenantID+registryID] = at
	m.keyPuts++
	return nil
}

func newVerifier(store Store) (*Verifier, *time.Time) {
	now := testNow
	v := New(store)
	v.Now = func() time.Time { return now }
	return v, &now
}

var scope = Scope{TenantID: "t1", RegistryID: "r1"}

func TestVerify_States(t *testing.T) {
	k := newKey(t, "k1", time.Time{})
	good := signedBy(t, k, msg)
	tampered := good
	tampered.Message = []byte("pkg@1.0.0:sha512-BBBB")
	ctx := context.Background()

	for _, tc := range []struct {
		name string
		src  *fakeSource
		want State
	}{
		{"verified", &fakeSource{signed: good, keys: []registry.SigningKey{k.key}, keysExpected: true}, StateVerified},
		{"invalid", &fakeSource{signed: tampered, keys: []registry.SigningKey{k.key}, keysExpected: true}, StateInvalid},
		{"unsigned", &fakeSource{signed: registry.SignedVersion{Message: []byte(msg)}, keys: []registry.SigningKey{k.key}, keysExpected: true}, StateUnsigned},
		{"signatures unreadable", &fakeSource{signedErr: errors.New("boom"), keysExpected: true}, StateUnverifiable},
		{"keys unreachable", &fakeSource{signed: good, keysErr: context.DeadlineExceeded, keysExpected: true}, StateUnverifiable},
		// The public registry always publishes keys, so an answer that it has
		// none is a failure, not a pass an upstream could use to skip the check.
		{"public registry without keys", &fakeSource{signed: good, keysErr: registry.ErrNoSigningKeys, keysExpected: true}, StateUnverifiable},
		{"private registry without keys", &fakeSource{signed: good, keysErr: registry.ErrNoSigningKeys}, StateNotApplicable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v, _ := newVerifier(nil)
			r := v.Verify(ctx, scope, tc.src)
			if r.State != tc.want {
				t.Fatalf("state = %q (%s), want %q", r.State, r.Reason, tc.want)
			}
			if !r.VerifiedAt.Equal(testNow) {
				t.Fatalf("verified at %v, want the verifier's clock", r.VerifiedAt)
			}
			if !r.Passes() && r.Reason == "" {
				t.Fatal("a record that does not pass must say why")
			}
		})
	}
}

func TestVerify_RecordsAreStampedWithTheSignatureScheme(t *testing.T) {
	k := newKey(t, "k1", time.Time{})
	v, _ := newVerifier(nil)
	for _, src := range []*fakeSource{
		{signed: signedBy(t, k, msg), keys: []registry.SigningKey{k.key}, keysExpected: true},
		{signed: signedBy(t, k, msg), keysErr: context.DeadlineExceeded, keysExpected: true},
		{signed: signedBy(t, k, msg), keysErr: registry.ErrNoSigningKeys},
		{signedErr: errors.New("boom")},
	} {
		if r := v.Verify(context.Background(), scope, src); r.Scheme != registry.SchemeSignature {
			t.Errorf("state %q has scheme %q, want %q", r.State, r.Scheme, registry.SchemeSignature)
		}
	}
}

// A verdict an adapter reached on a file's own bytes keeps its scheme, and is
// stamped with the time it was made.
func TestJudge_KeepsTheAdaptersSchemeAndStampsTheTime(t *testing.T) {
	v, now := newVerifier(nil)
	*now = testNow.Add(time.Hour)
	r := v.Judge(registry.Verification{State: registry.VerificationInvalid, Scheme: registry.SchemeChecksumDatabase, KeyID: "sum.golang.org", Reason: "hash mismatch"})
	if r.State != StateInvalid || r.Scheme != registry.SchemeChecksumDatabase || r.KeyID != "sum.golang.org" || r.Reason != "hash mismatch" || !r.VerifiedAt.Equal(*now) {
		t.Fatalf("record = %+v", r)
	}
}

func TestVerify_PassesOnlyVerifiedOrNotApplicable(t *testing.T) {
	for state, want := range map[State]bool{
		StateVerified: true, StateNotApplicable: true,
		StateUnsigned: false, StateInvalid: false, StateUnverifiable: false, "": false,
	} {
		if got := (Record{State: state}).Passes(); got != want {
			t.Errorf("Passes(%q) = %v, want %v", state, got, want)
		}
	}
}

func TestVerify_PublishTimeIsOnlyAskedForWhenAnExpiredKeyNeedsIt(t *testing.T) {
	ctx := context.Background()

	live := newKey(t, "live", time.Time{})
	v, _ := newVerifier(nil)
	src := &fakeSource{signed: signedBy(t, live, msg), keys: []registry.SigningKey{live.key}}
	v.Verify(ctx, scope, src)
	if n := src.releasedAsk.Load(); n != 0 {
		t.Fatalf("publish time asked %d times for a key that has not expired", n)
	}

	expires := testNow.Add(-time.Hour)
	old := newKey(t, "old", expires)
	v, _ = newVerifier(nil)
	src = &fakeSource{signed: signedBy(t, old, msg), keys: []registry.SigningKey{old.key}, releasedAt: expires.Add(-time.Hour)}
	if r := v.Verify(ctx, scope, src); r.State != StateVerified {
		t.Fatalf("state = %q: %s", r.State, r.Reason)
	}
	if n := src.releasedAsk.Load(); n != 1 {
		t.Fatalf("publish time asked %d times, want 1", n)
	}
}

func TestKeys_FetchedOnceWithinTheirTTL(t *testing.T) {
	k := newKey(t, "k1", time.Time{})
	v, _ := newVerifier(newMemStore())
	ctx := context.Background()

	src := &fakeSource{signed: signedBy(t, k, msg), keys: []registry.SigningKey{k.key}, keysExpected: true}
	for range 3 {
		if r := v.Verify(ctx, scope, src); r.State != StateVerified {
			t.Fatalf("state = %q", r.State)
		}
	}
	if n := src.keyFetches.Load(); n != 1 {
		t.Fatalf("keys fetched %d times, want 1", n)
	}

	next := &fakeSource{signed: signedBy(t, k, "pkg@1.0.1:sha512-CCCC"), keys: []registry.SigningKey{k.key}, keysExpected: true}
	v.Verify(ctx, scope, next)
	if n := next.keyFetches.Load(); n != 0 {
		t.Fatalf("keys fetched %d times for a second version, want 0", n)
	}
}

func TestKeys_SurviveARestart(t *testing.T) {
	k := newKey(t, "k1", time.Time{})
	store := newMemStore()
	ctx := context.Background()

	first, _ := newVerifier(store)
	first.Verify(ctx, scope, &fakeSource{signed: signedBy(t, k, msg), keys: []registry.SigningKey{k.key}, keysExpected: true})
	if store.keyPuts != 1 {
		t.Fatalf("keys stored %d times, want 1", store.keyPuts)
	}

	// A new process: nothing in memory, the upstream unreachable.
	restarted, _ := newVerifier(store)
	src := &fakeSource{signed: signedBy(t, k, msg), keysErr: context.DeadlineExceeded, keysExpected: true}
	if r := restarted.Verify(ctx, scope, src); r.State != StateVerified {
		t.Fatalf("state = %q: %s", r.State, r.Reason)
	}
	if n := src.keyFetches.Load(); n != 0 {
		t.Fatalf("upstream asked for keys %d times after a restart with fresh stored keys, want 0", n)
	}
}

func TestKeys_LastGoodUsedWhenARefreshFails(t *testing.T) {
	k := newKey(t, "k1", time.Time{})
	v, now := newVerifier(newMemStore())
	ctx := context.Background()

	v.Verify(ctx, scope, &fakeSource{signed: signedBy(t, k, msg), keys: []registry.SigningKey{k.key}, keysExpected: true})

	*now = now.Add(3 * keysTTL) // far past the TTL, and the upstream is down
	down := &fakeSource{signed: signedBy(t, k, "pkg@1.0.1:sha512-CCCC"), keysErr: context.DeadlineExceeded, keysExpected: true}
	if r := v.Verify(ctx, scope, down); r.State != StateVerified {
		t.Fatalf("state = %q: an outage must not lose keys already held", r.State)
	}
	if n := down.keyFetches.Load(); n != 1 {
		t.Fatalf("upstream asked %d times, want one refresh attempt", n)
	}
}

func TestKeys_NoKeysAnswerIsNotMaskedByTheCache(t *testing.T) {
	k := newKey(t, "k1", time.Time{})
	v, now := newVerifier(newMemStore())
	ctx := context.Background()

	v.Verify(ctx, scope, &fakeSource{signed: signedBy(t, k, msg), keys: []registry.SigningKey{k.key}, keysExpected: true})
	*now = now.Add(2 * keysTTL)

	gone := &fakeSource{signed: signedBy(t, k, msg), keysErr: registry.ErrNoSigningKeys, keysExpected: true}
	if r := v.Verify(ctx, scope, gone); r.State != StateUnverifiable {
		t.Fatalf("state = %q, want an upstream that withdrew its keys not to verify from the stale list", r.State)
	}
}

func TestKeys_RefetchedOnRotation(t *testing.T) {
	old := newKey(t, "old", time.Time{})
	fresh := newKey(t, "fresh", time.Time{})
	v, now := newVerifier(newMemStore())
	ctx := context.Background()

	v.Verify(ctx, scope, &fakeSource{signed: signedBy(t, old, msg), keys: []registry.SigningKey{old.key}, keysExpected: true})

	*now = now.Add(2 * keysRefetchAfter)
	rotated := &fakeSource{signed: signedBy(t, fresh, "pkg@2.0.0:sha512-DDDD"), keys: []registry.SigningKey{old.key, fresh.key}, keysExpected: true}
	if r := v.Verify(ctx, scope, rotated); r.State != StateVerified {
		t.Fatalf("state = %q after rotation: %s", r.State, r.Reason)
	}
	if n := rotated.keyFetches.Load(); n != 1 {
		t.Fatalf("keys fetched %d times, want 1 refetch for the unknown key id", n)
	}
}

func TestKeys_UnknownKeyDoesNotHammerTheUpstream(t *testing.T) {
	known := newKey(t, "known", time.Time{})
	stranger := newKey(t, "stranger", time.Time{})
	v, _ := newVerifier(newMemStore())
	ctx := context.Background()

	var fetches int32
	for i := range 5 {
		src := &fakeSource{signed: signedBy(t, stranger, "pkg@1.0."+string(rune('0'+i))+":x"), keys: []registry.SigningKey{known.key}, keysExpected: true}
		if r := v.Verify(ctx, scope, src); r.State != StateInvalid {
			t.Fatalf("state = %q, want a signature by an unpublished key to be invalid", r.State)
		}
		fetches += src.keyFetches.Load()
	}
	if fetches != 1 {
		t.Fatalf("keys fetched %d times within the refetch window, want 1", fetches)
	}
}

func TestKeys_ScopedPerTenantAndRegistry(t *testing.T) {
	k := newKey(t, "k1", time.Time{})
	v, _ := newVerifier(newMemStore())
	ctx := context.Background()

	for _, s := range []Scope{{TenantID: "t1", RegistryID: "r1"}, {TenantID: "t2", RegistryID: "r1"}, {TenantID: "t1", RegistryID: "r2"}} {
		src := &fakeSource{signed: signedBy(t, k, msg), keys: []registry.SigningKey{k.key}, keysExpected: true}
		v.Verify(ctx, s, src)
		if n := src.keyFetches.Load(); n != 1 {
			t.Fatalf("scope %+v fetched keys %d times, want its own fetch", s, n)
		}
	}
}

func TestStoredAndSave(t *testing.T) {
	store := newMemStore()
	v, now := newVerifier(store)
	ctx := context.Background()

	if _, ok, err := v.Stored(ctx, "t1", "key"); err != nil || ok {
		t.Fatalf("Stored before anything is saved = %v, %v", ok, err)
	}

	if err := v.Save(ctx, "t1", "key", Record{State: StateVerified, KeyID: "k1"}); err != nil {
		t.Fatal(err)
	}
	if r, ok, _ := v.Stored(ctx, "t1", "key"); !ok || r.State != StateVerified {
		t.Fatalf("Stored = %+v, %v", r, ok)
	}

	// Served from memory: the store is not asked again within the TTL.
	store.getErr = errors.New("store down")
	if _, ok, err := v.Stored(ctx, "t1", "key"); err != nil || !ok {
		t.Fatalf("a recent record must not need the store: ok=%v err=%v", ok, err)
	}

	// Past the TTL it is read again, and a store failure is reported rather
	// than mistaken for "never verified".
	*now = now.Add(2 * passTTL)
	if _, _, err := v.Stored(ctx, "t1", "key"); err == nil {
		t.Fatal("a store failure must reach the caller")
	}
	store.getErr = nil
	if _, ok, _ := v.Stored(ctx, "t1", "key"); !ok {
		t.Fatal("the record must come back from the store")
	}

	if _, ok, _ := v.Stored(ctx, "t2", "key"); ok {
		t.Fatal("another tenant read this tenant's record")
	}
}

func TestStored_FailingRecordsAreRememberedBriefly(t *testing.T) {
	v, now := newVerifier(newMemStore())
	ctx := context.Background()
	_ = v.Save(ctx, "t1", "key", Record{State: StateUnverifiable})

	// Let the stored copy change underneath: after the short TTL the new
	// verdict is picked up, which is how an unverifiable file recovers.
	_ = v.Store.Put(ctx, "t1", "key", Record{State: StateVerified})
	if r, _, _ := v.Stored(ctx, "t1", "key"); r.State != StateUnverifiable {
		t.Fatalf("state = %q, want the remembered record within its TTL", r.State)
	}
	*now = now.Add(2 * failTTL)
	if r, _, _ := v.Stored(ctx, "t1", "key"); r.State != StateVerified {
		t.Fatalf("state = %q, want the stored record after the TTL", r.State)
	}
}

func TestVerifier_WithoutAStoreKeepsEverythingInMemory(t *testing.T) {
	k := newKey(t, "k1", time.Time{})
	v, _ := newVerifier(nil)
	ctx := context.Background()

	src := &fakeSource{signed: signedBy(t, k, msg), keys: []registry.SigningKey{k.key}, keysExpected: true}
	if r := v.Verify(ctx, scope, src); r.State != StateVerified {
		t.Fatalf("state = %q", r.State)
	}
	if err := v.Save(ctx, "t1", "key", Record{State: StateVerified}); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := v.Stored(ctx, "t1", "key"); !ok {
		t.Fatal("a saved record must be readable without a store")
	}
}
