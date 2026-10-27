package signature

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/kurra-dev/kurra/internal/registry"
)

const (
	keysTTL          = time.Hour
	keysRefetchAfter = time.Minute
	passTTL          = 10 * time.Minute
	failTTL          = time.Minute
	memoMax          = 20000
)

// Verifier verifies and records signatures. The zero value is not usable;
// build one with New.
type Verifier struct {
	// Store persists records and keys; nil keeps them in memory only.
	Store Store
	// Now defaults to time.Now.
	Now func() time.Time
	// Revocations, when set, lets StoredFor distrust a verification made
	// before a key was revoked.
	Revocations Revocations

	fetch singleflight.Group
	mu    sync.Mutex
	keys  map[string]keyEntry
	recs  map[string]recEntry
}

// New returns a Verifier over store, which may be nil.
func New(store Store) *Verifier {
	return &Verifier{Store: store, keys: make(map[string]keyEntry), recs: make(map[string]recEntry)}
}

func (v *Verifier) now() time.Time {
	if v.Now != nil {
		return v.Now()
	}
	return time.Now()
}

type keyEntry struct {
	keys      []registry.SigningKey
	fetchedAt time.Time
}

type recEntry struct {
	rec     Record
	expires time.Time
}

// Verify judges the artifact src describes. It reads from the upstream only
// what it lacks: the keys come from memory or the store while they are
// fresh, and the last good keys are kept when a refresh fails. It records
// nothing; Save does.
func (v *Verifier) Verify(ctx context.Context, scope Scope, src Source) Record {
	signed, err := src.Signed(ctx)
	if err != nil {
		slog.WarnContext(ctx, "registry signature: read signatures failed", "err", err)
		return v.stamp(Record{State: StateUnverifiable, Reason: "the registry's signatures for this version could not be read"})
	}

	keys, err := v.keysFor(ctx, scope, src, signed.Signatures)
	switch {
	case errors.Is(err, registry.ErrNoSigningKeys) && !src.KeysExpected():
		// A private registry that signs nothing has nothing to verify.
		return v.stamp(Record{State: StateNotApplicable})
	case errors.Is(err, registry.ErrNoSigningKeys):
		return v.stamp(Record{State: StateUnverifiable, Reason: "the upstream registry publishes no signing keys"})
	case err != nil:
		slog.WarnContext(ctx, "registry signature: fetch signing keys failed", "err", err)
		return v.stamp(Record{State: StateUnverifiable, Reason: "the upstream registry's signing keys could not be fetched"})
	}

	publishedAt := signed.PublishedAt
	if publishedAt.IsZero() && namesExpiredKey(signed.Signatures, keys, v.now()) {
		publishedAt, _ = src.ReleasedAt(ctx)
	}
	return v.stamp(verifySigned(signed, keys, publishedAt, v.now()))
}

func (v *Verifier) stamp(r Record) Record {
	r.VerifiedAt = v.now()
	r.Scheme = registry.SchemeSignature
	return r
}

// Judge turns a verification an adapter made of a file's own bytes into the
// record kept for it.
func (v *Verifier) Judge(verification registry.Verification) Record {
	return RecordOf(verification, v.now())
}

func namesExpiredKey(sigs []registry.Signature, keys []registry.SigningKey, now time.Time) bool {
	for _, s := range sigs {
		for _, k := range keys {
			if k.ID == s.KeyID && !k.Expires.IsZero() && !now.Before(k.Expires) {
				return true
			}
		}
	}
	return false
}

// keysFor returns the upstream's keys. They are refetched when stale, or
// when a signature names a key the cache lacks (a rotation), at most once a
// minute. A failed refresh falls back to the last good keys: they are public
// and an expired key still verifies what it signed.
func (v *Verifier) keysFor(ctx context.Context, scope Scope, src Source, sigs []registry.Signature) ([]registry.SigningKey, error) {
	scopeKey := scope.TenantID + "\x00" + scope.RegistryID
	entry, have := v.cachedKeys(ctx, scope, scopeKey)
	if have {
		age := v.now().Sub(entry.fetchedAt)
		if age < keysTTL && (age < keysRefetchAfter || hasAll(entry.keys, sigs)) {
			return entry.keys, nil
		}
	}

	out, err, _ := v.fetch.Do(scopeKey, func() (any, error) {
		keys, err := src.Keys(ctx)
		if err != nil {
			return nil, err
		}
		fetched := keyEntry{keys: keys, fetchedAt: v.now()}
		v.mu.Lock()
		v.keys[scopeKey] = fetched
		v.mu.Unlock()
		if v.Store != nil && scope.RegistryID != "" {
			if err := v.Store.PutKeys(ctx, scope.TenantID, scope.RegistryID, keys, fetched.fetchedAt); err != nil {
				slog.WarnContext(ctx, "registry signature: store signing keys failed", "err", err)
			}
		}
		return keys, nil
	})
	if err != nil {
		if have && !errors.Is(err, registry.ErrNoSigningKeys) {
			slog.WarnContext(ctx, "registry signature: refresh signing keys failed, using the last good keys", "err", err)
			return entry.keys, nil
		}
		return nil, err
	}
	return out.([]registry.SigningKey), nil
}

func (v *Verifier) cachedKeys(ctx context.Context, scope Scope, scopeKey string) (keyEntry, bool) {
	v.mu.Lock()
	e, ok := v.keys[scopeKey]
	v.mu.Unlock()
	if ok || v.Store == nil || scope.RegistryID == "" {
		return e, ok
	}
	keys, at, found, err := v.Store.Keys(ctx, scope.TenantID, scope.RegistryID)
	if err != nil {
		slog.WarnContext(ctx, "registry signature: load signing keys failed", "err", err)
		return keyEntry{}, false
	}
	if !found {
		return keyEntry{}, false
	}
	e = keyEntry{keys: keys, fetchedAt: at}
	v.mu.Lock()
	v.keys[scopeKey] = e
	v.mu.Unlock()
	return e, true
}

func hasAll(keys []registry.SigningKey, sigs []registry.Signature) bool {
	for _, s := range sigs {
		found := false
		for _, k := range keys {
			if k.ID == s.KeyID {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// Stored returns the record kept for a cached file, from memory when it was
// read or saved recently. It contacts no upstream. ok is false when none was
// recorded.
func (v *Verifier) Stored(ctx context.Context, tenantID, storageKey string) (Record, bool, error) {
	key := tenantID + "\x00" + storageKey
	v.mu.Lock()
	e, ok := v.recs[key]
	if ok && !v.now().Before(e.expires) {
		delete(v.recs, key)
		ok = false
	}
	v.mu.Unlock()
	if ok {
		return e.rec, true, nil
	}
	if v.Store == nil {
		return Record{}, false, nil
	}
	rec, found, err := v.Store.Get(ctx, tenantID, storageKey)
	if err != nil || !found {
		return Record{}, false, err
	}
	v.remember(key, rec)
	return rec, true, nil
}

// Revocations says when a registry last had a signing key revoked.
type Revocations interface {
	// LastRevoked is the zero time when no key of the registry was revoked.
	LastRevoked(ctx context.Context, tenantID, registryID string) (time.Time, error)
}

// revokeSlack covers the clock difference between the database that stamps a
// revoke and the replica that stamped a verification: a verification started
// before a revoke can finish just after it.
const revokeSlack = 5 * time.Second

// StoredFor is Stored for a file of a registry, except that it returns no
// record for a file whose signature was verified before the registry last
// revoked a key. The key that vouched for it may be the one revoked, and a
// record keeps no more than the key's name, so the file is judged again; a
// verification by a key that is still active passes again at once. This reads
// the revocation time, not the record, so a record kept in memory or by
// another replica is judged the same way.
func (v *Verifier) StoredFor(ctx context.Context, scope Scope, storageKey string) (Record, bool, error) {
	rec, ok, err := v.Stored(ctx, scope.TenantID, storageKey)
	if err != nil || !ok || v.Revocations == nil || scope.RegistryID == "" || !vouchedByRegisteredKey(rec) {
		return rec, ok, err
	}
	last, err := v.Revocations.LastRevoked(ctx, scope.TenantID, scope.RegistryID)
	if err != nil {
		slog.WarnContext(ctx, "registry signature: read key revocations failed, judging the file again", "err", err)
		return Record{}, false, nil
	}
	if !last.IsZero() && rec.VerifiedAt.Before(last.Add(revokeSlack)) {
		return Record{}, false, nil
	}
	return rec, true, nil
}

// vouchedByRegisteredKey reports whether rec is a verified signature, the kind
// a key a tenant registered on the registry can have made.
func vouchedByRegisteredKey(rec Record) bool {
	return rec.State == StateVerified && (rec.Scheme == registry.SchemeSignature || rec.Scheme == "")
}

// Save records rec against the cached file.
func (v *Verifier) Save(ctx context.Context, tenantID, storageKey string, rec Record) error {
	if v.Store != nil {
		if err := v.Store.Put(ctx, tenantID, storageKey, rec); err != nil {
			return err
		}
	}
	v.remember(tenantID+"\x00"+storageKey, rec)
	return nil
}

// StoredAttestation returns the build attestation record kept for a cached
// file. It contacts no upstream. ok is false when none was recorded.
func (v *Verifier) StoredAttestation(ctx context.Context, tenantID, storageKey string) (Record, bool, error) {
	key := "att\x00" + tenantID + "\x00" + storageKey
	v.mu.Lock()
	e, ok := v.recs[key]
	if ok && !v.now().Before(e.expires) {
		delete(v.recs, key)
		ok = false
	}
	v.mu.Unlock()
	if ok {
		return e.rec, true, nil
	}
	if v.Store == nil {
		return Record{}, false, nil
	}
	rec, found, err := v.Store.GetAttestation(ctx, tenantID, storageKey)
	if err != nil || !found {
		return Record{}, false, err
	}
	v.remember(key, rec)
	return rec, true, nil
}

// SaveAttestation records rec as the build attestation record of the cached
// file.
func (v *Verifier) SaveAttestation(ctx context.Context, tenantID, storageKey string, rec Record) error {
	if v.Store != nil {
		if err := v.Store.PutAttestation(ctx, tenantID, storageKey, rec); err != nil {
			return err
		}
	}
	v.remember("att\x00"+tenantID+"\x00"+storageKey, rec)
	return nil
}

func (v *Verifier) remember(key string, rec Record) {
	ttl := failTTL
	if rec.Passes() {
		ttl = passTTL
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.recs) >= memoMax {
		clear(v.recs)
	}
	v.recs[key] = recEntry{rec: rec, expires: v.now().Add(ttl)}
}
