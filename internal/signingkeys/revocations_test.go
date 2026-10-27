package signingkeys

import (
	"context"
	"errors"
	"testing"
	"time"
)

type listStore struct {
	Store
	keys  []Key
	err   error
	lists int
}

func (s *listStore) List(context.Context, string, string) ([]Key, error) {
	s.lists++
	return s.keys, s.err
}

func (s *listStore) Revoke(_ context.Context, _, _, id string) (Key, error) {
	now := time.Now()
	for i := range s.keys {
		if s.keys[i].ID == id {
			s.keys[i].RevokedAt = &now
			return s.keys[i], nil
		}
	}
	return Key{}, ErrNotFound
}

func TestRevocations_LastRevoked(t *testing.T) {
	at := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	later := at.Add(time.Hour)
	store := &listStore{keys: []Key{{ID: "a", RevokedAt: &at}, {ID: "b"}, {ID: "c", RevokedAt: &later}}}
	r := NewRevocations(store, time.Minute)

	got, err := r.LastRevoked(context.Background(), "t1", "r1")
	if err != nil || !got.Equal(later) {
		t.Fatalf("LastRevoked = %v, %v; want %v", got, err, later)
	}

	if got, _ := NewRevocations(&listStore{}, time.Minute).LastRevoked(context.Background(), "t1", "r1"); !got.IsZero() {
		t.Errorf("a registry with no revoked key = %v, want the zero time", got)
	}
	if got, err := NewRevocations(&listStore{err: ErrNotFound}, time.Minute).LastRevoked(context.Background(), "t1", "other"); err != nil || !got.IsZero() {
		t.Errorf("another tenant's registry = %v, %v; want the zero time", got, err)
	}
	if _, err := NewRevocations(&listStore{err: errors.New("db down")}, time.Minute).LastRevoked(context.Background(), "t1", "r1"); err == nil {
		t.Error("a failed lookup was reported as no revocation")
	}
}

func TestRevocations_RemembersForTheTTLAndForgetsOnRevoke(t *testing.T) {
	store := &listStore{keys: []Key{{ID: "a"}, {ID: "b"}}}
	now := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	r := NewRevocations(store, 5*time.Second)
	r.Now = func() time.Time { return now }
	ctx := context.Background()

	if last, _ := r.LastRevoked(ctx, "t1", "r1"); !last.IsZero() {
		t.Fatalf("nothing revoked yet, got %v", last)
	}
	_, _ = r.LastRevoked(ctx, "t1", "r1")
	if store.lists != 1 {
		t.Fatalf("the key list was read %d times within the TTL, want 1", store.lists)
	}

	if _, err := r.Revoke(ctx, "t1", "r1", "a"); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if last, _ := r.LastRevoked(ctx, "t1", "r1"); last.IsZero() {
		t.Fatal("the revoke was not seen until the TTL ran out")
	}

	now = now.Add(6 * time.Second)
	_, _ = r.LastRevoked(ctx, "t1", "r1")
	if store.lists != 3 {
		t.Fatalf("the key list was read %d times, want a fresh read after the TTL", store.lists)
	}
}
