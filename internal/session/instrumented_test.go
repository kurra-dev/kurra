package session

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/kurra-dev/kurra/internal/auth"
)

// fakeStore is a minimal in-memory Store, for asserting the instrumented
// decorator passes calls (and their results) through unchanged — same
// shape as storage's fakeStore (internal/storage/instrumented_test.go).
type fakeStore struct {
	verifyErr error
	principal auth.Principal
}

func (s *fakeStore) Create(ctx context.Context, userID, tenantID, userAgent, ip string, maxLifetime, idleTimeout time.Duration, authTime time.Time) (string, Session, error) {
	return "plaintext", Session{TenantID: tenantID, ExpiresAt: time.Now().Add(maxLifetime)}, nil
}

func (s *fakeStore) Verify(ctx context.Context, plaintext string) (auth.Principal, error) {
	if s.verifyErr != nil {
		return auth.Principal{}, s.verifyErr
	}
	return s.principal, nil
}

func (s *fakeStore) Revoke(ctx context.Context, plaintext string) error { return nil }

func (s *fakeStore) RevokeAllForUser(ctx context.Context, userID string) error { return nil }

func (s *fakeStore) RevokeAllForUserInTenant(ctx context.Context, userID, tenantID string) error {
	return nil
}

func (s *fakeStore) ListSessionsForUser(ctx context.Context, userID string) ([]Session, error) {
	return nil, nil
}

func (s *fakeStore) RevokeByID(ctx context.Context, id string) error { return nil }

func (s *fakeStore) RevokeAllForUserExcept(ctx context.Context, userID, exceptID string) error {
	return nil
}

func (s *fakeStore) LastSeenForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error) {
	return nil, nil
}

func TestNewInstrumentedStore_PassThrough(t *testing.T) {
	tp := sdktrace.NewTracerProvider()
	defer func() { _ = tp.Shutdown(context.Background()) }()

	next := &fakeStore{principal: auth.Principal{TenantID: "t1"}}
	store := NewInstrumentedStore(next, tp)

	ctx := context.Background()
	plaintext, sess, err := store.Create(ctx, "u1", "t1", "ua", "127.0.0.1", time.Hour, time.Hour, time.Time{})
	if err != nil || plaintext != "plaintext" || sess.TenantID != "t1" {
		t.Fatalf("Create: got (%q, %+v, %v)", plaintext, sess, err)
	}

	principal, err := store.Verify(ctx, plaintext)
	if err != nil || principal.TenantID != "t1" {
		t.Fatalf("Verify: got (%+v, %v)", principal, err)
	}

	if err := store.Revoke(ctx, plaintext); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if err := store.RevokeAllForUser(ctx, "u1"); err != nil {
		t.Fatalf("RevokeAllForUser: %v", err)
	}
}

// TestNewInstrumentedStore_VerifyOutcome mirrors
// auth.TestNewInstrumentedTokenStore_VerifyTokenOutcome: an
// ErrInvalidSession result is a normal, expected outcome and must never
// mark the span as an error, while a genuine Store failure must.
func TestNewInstrumentedStore_VerifyOutcome(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	defer func() { _ = tp.Shutdown(context.Background()) }()

	cases := []struct {
		name          string
		verifyErr     error
		wantOutcome   string
		wantSpanError bool
	}{
		{name: "valid", verifyErr: nil, wantOutcome: "valid", wantSpanError: false},
		{name: "invalid", verifyErr: ErrInvalidSession, wantOutcome: "invalid", wantSpanError: false},
		{name: "store error", verifyErr: errors.New("db unreachable"), wantOutcome: "error", wantSpanError: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			next := &fakeStore{verifyErr: tc.verifyErr, principal: auth.Principal{TenantID: "t1"}}
			store := NewInstrumentedStore(next, tp)

			_, _ = store.Verify(context.Background(), "sess_x")

			ended := recorder.Ended()
			span := ended[len(ended)-1]
			if span.Name() != "session.verify" {
				t.Fatalf("span name = %q, want session.verify", span.Name())
			}
			var outcome string
			for _, attr := range span.Attributes() {
				if string(attr.Key) == "session.outcome" {
					outcome = attr.Value.AsString()
				}
			}
			if outcome != tc.wantOutcome {
				t.Errorf("session.outcome = %q, want %q", outcome, tc.wantOutcome)
			}
			gotSpanError := span.Status().Code == codes.Error
			if gotSpanError != tc.wantSpanError {
				t.Errorf("span marked as error = %v, want %v", gotSpanError, tc.wantSpanError)
			}
		})
	}
}
