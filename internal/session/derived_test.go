package session

import (
	"context"
	"errors"
	"testing"
	"time"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// derivingStore is a fakeStore that also records derived sessions.
type derivingStore struct {
	fakeStore
	created []Origin
	plain   int
}

func (s *derivingStore) Create(ctx context.Context, userID, tenantID, userAgent, ip string, maxLifetime, idleTimeout time.Duration, authTime time.Time) (string, Session, error) {
	s.plain++
	return s.fakeStore.Create(ctx, userID, tenantID, userAgent, ip, maxLifetime, idleTimeout, authTime)
}

func (s *derivingStore) CreateDerived(_ context.Context, userID, tenantID, _, _ string, maxLifetime, _ time.Duration, origin Origin) (string, Session, error) {
	s.created = append(s.created, origin)
	return "derived", Session{UserID: userID, TenantID: tenantID, ExpiresAt: time.Now().Add(maxLifetime)}, nil
}

func TestCreateFrom(t *testing.T) {
	ctx := context.Background()
	authTime := time.Now().Add(-time.Hour)

	t.Run("a session that is its own root is created as Create does", func(t *testing.T) {
		for name, root := range map[string]string{"no root": "", "own user": "u1"} {
			s := &derivingStore{}
			if _, _, err := CreateFrom(ctx, s, "u1", "t1", "ua", "ip", time.Hour, time.Hour, Origin{AuthTime: authTime, RootUserID: root}); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if s.plain != 1 || len(s.created) != 0 {
				t.Errorf("%s: Create called %d, CreateDerived %d; want 1 and 0", name, s.plain, len(s.created))
			}
		}
	})

	t.Run("a session derived from another user goes through CreateDerived", func(t *testing.T) {
		s := &derivingStore{}
		origin := Origin{AuthTime: authTime, RootUserID: "u0"}
		if _, _, err := CreateFrom(ctx, s, "u1", "t1", "ua", "ip", time.Hour, time.Hour, origin); err != nil {
			t.Fatal(err)
		}
		if s.plain != 0 || len(s.created) != 1 || s.created[0] != origin {
			t.Fatalf("Create called %d, CreateDerived %+v; want only CreateDerived with %+v", s.plain, s.created, origin)
		}
	})

	t.Run("fails closed on a store that cannot record the root", func(t *testing.T) {
		s := &fakeStore{}
		plaintext, _, err := CreateFrom(ctx, s, "u1", "t1", "ua", "ip", time.Hour, time.Hour, Origin{RootUserID: "u0"})
		if !errors.Is(err, ErrLineageUnsupported) || plaintext != "" {
			t.Fatalf("plaintext %q, err %v; want ErrLineageUnsupported and no session", plaintext, err)
		}
	})
}

func TestInstrumentedStore_ForwardsCreateDerived(t *testing.T) {
	tp := sdktrace.NewTracerProvider()
	defer func() { _ = tp.Shutdown(context.Background()) }()
	ctx := context.Background()
	origin := Origin{RootUserID: "u0"}

	next := &derivingStore{}
	if _, _, err := CreateFrom(ctx, NewInstrumentedStore(next, tp), "u1", "t1", "ua", "ip", time.Hour, time.Hour, origin); err != nil {
		t.Fatal(err)
	}
	if len(next.created) != 1 || next.created[0] != origin {
		t.Fatalf("wrapped store saw %+v, want %+v", next.created, origin)
	}

	// Wrapping a store that cannot derive stays fail-closed.
	if _, _, err := CreateFrom(ctx, NewInstrumentedStore(&fakeStore{}, tp), "u1", "t1", "ua", "ip", time.Hour, time.Hour, origin); !errors.Is(err, ErrLineageUnsupported) {
		t.Fatalf("err = %v, want ErrLineageUnsupported", err)
	}
}
