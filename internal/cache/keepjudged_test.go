package cache

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signature"
)

// rowStore is a signature.Store that, like the catalog, keeps a record only
// for a file that has a row.
type rowStore struct {
	mu   sync.Mutex
	rows map[string]bool
	sig  map[string]signature.Record
	att  map[string]signature.Record
}

func newRowStore() *rowStore {
	return &rowStore{rows: map[string]bool{}, sig: map[string]signature.Record{}, att: map[string]signature.Record{}}
}

func (s *rowStore) Get(_ context.Context, _, key string) (signature.Record, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.sig[key]
	return r, ok, nil
}

func (s *rowStore) Put(_ context.Context, _, key string, rec signature.Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rows[key] {
		s.sig[key] = rec
	}
	return nil
}

func (s *rowStore) GetAttestation(_ context.Context, _, key string) (signature.Record, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.att[key]
	return r, ok, nil
}

func (s *rowStore) PutAttestation(_ context.Context, _, key string, rec signature.Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rows[key] {
		s.att[key] = rec
	}
	return nil
}

func (s *rowStore) Keys(context.Context, string, string) ([]registry.SigningKey, time.Time, bool, error) {
	return nil, time.Time{}, false, nil
}

func (s *rowStore) PutKeys(context.Context, string, string, []registry.SigningKey, time.Time) error {
	return nil
}

// A verdict judged before the file was stored (a manifest a tag resolved to)
// had no record to land on; once the file is stored it is written there, and
// nothing is verified again.
func TestKeepJudged_WritesTheVerdictJudgedBeforeTheFileWasStored(t *testing.T) {
	gw := New(nil, WithUpstreamRateLimit(0, 0))
	store := newRowStore()
	gw.Signatures = signature.New(store)
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "docker", Name: "actions/actions-runner", Path: "manifests/sha256:" + "a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f90", RegistryID: "r1"}
	key := storageKey(principal, art)
	sig := signature.Record{State: signature.StateUnverifiable, Scheme: "signature", Reason: "no keys"}
	att := signature.Record{State: signature.StateVerified, Scheme: "attestation", KeyID: "https://github.com/actions/runner/.github/workflows/release.yml@refs/heads/main"}

	// Judged while the file has no row: lost from the store, held in memory.
	gw.saveSignature(context.Background(), principal, key, sig)
	gw.saveAttestation(context.Background(), principal, key, att)
	if _, ok, _ := store.GetAttestation(context.Background(), "t1", key); ok {
		t.Fatal("a record landed on a file with no row")
	}

	// Stored: the row exists, and the verdict is written to it.
	store.rows[key] = true
	gw.KeepJudged(context.Background(), principal, art)
	if got, ok, _ := store.Get(context.Background(), "t1", key); !ok || got.State != sig.State {
		t.Fatalf("registry signature record = %+v, %v", got, ok)
	}
	if got, ok, _ := store.GetAttestation(context.Background(), "t1", key); !ok || got.State != att.State || got.KeyID != att.KeyID {
		t.Fatalf("build attestation record = %+v, %v", got, ok)
	}

	// No verdict held: nothing to write.
	other := art
	other.Path = "manifests/sha256:" + "0f0e0d0c0b0a09080706050403020100f0e0d0c0b0a09080706050403020100"
	okey := storageKey(principal, other)
	store.rows[okey] = true
	gw.KeepJudged(context.Background(), principal, other)
	if _, ok, _ := store.Get(context.Background(), "t1", okey); ok {
		t.Fatal("a record was written for a file nothing judged")
	}
}
