package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

// fakeTokenStore is a minimal in-memory TokenStore, for asserting the
// instrumented decorator passes calls (and their results) through
// unchanged — same shape as storage's fakeStore
// (internal/storage/instrumented_test.go).
type fakeTokenStore struct {
	verifyErr error
	principal Principal
}

func (s *fakeTokenStore) CreateToken(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string) (Token, error) {
	return Token{TenantID: tenantID, Name: name, Role: role}, nil
}

func (s *fakeTokenStore) VerifyToken(ctx context.Context, plaintext string) (Principal, error) {
	if s.verifyErr != nil {
		return Principal{}, s.verifyErr
	}
	return s.principal, nil
}

func (s *fakeTokenStore) RevokeToken(ctx context.Context, tenantID, id string) error {
	return nil
}

func (s *fakeTokenStore) ListTokens(ctx context.Context, tenantID string, filter TokenListFilter) (TokenPage, error) {
	return TokenPage{Records: []Token{{TenantID: tenantID}}}, nil
}

func (s *fakeTokenStore) LastUsedForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error) {
	return nil, nil
}

func TestNewInstrumentedTokenStore_PassThrough(t *testing.T) {
	tp := sdktrace.NewTracerProvider()
	defer func() { _ = tp.Shutdown(context.Background()) }()

	next := &fakeTokenStore{principal: Principal{TenantID: "t1"}}
	store := NewInstrumentedTokenStore(next, tp)

	ctx := context.Background()
	token, err := store.CreateToken(ctx, "t1", "ci", tenancy.RoleMember, "")
	if err != nil || token.TenantID != "t1" {
		t.Fatalf("CreateToken: got (%+v, %v)", token, err)
	}

	principal, err := store.VerifyToken(ctx, "kurra_tok_x")
	if err != nil || principal.TenantID != "t1" {
		t.Fatalf("VerifyToken: got (%+v, %v)", principal, err)
	}

	if err := store.RevokeToken(ctx, "t1", "tok1"); err != nil {
		t.Fatalf("RevokeToken: %v", err)
	}

	page, err := store.ListTokens(ctx, "t1", TokenListFilter{})
	if err != nil || len(page.Records) != 1 {
		t.Fatalf("ListTokens: got (%v, %v)", page, err)
	}
}

// TestNewInstrumentedTokenStore_VerifyTokenOutcome asserts VerifyToken's
// span carries the right auth.outcome attribute, and — critically — that
// an ErrInvalidToken result is never marked as a span error (an
// expected, routine outcome for a malformed/expired token, not a server
// failure — see instrumented.go's doc comment), while a genuine Store
// failure is.
func TestNewInstrumentedTokenStore_VerifyTokenOutcome(t *testing.T) {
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
		{name: "invalid", verifyErr: ErrInvalidToken, wantOutcome: "invalid", wantSpanError: false},
		{name: "store error", verifyErr: errors.New("db unreachable"), wantOutcome: "error", wantSpanError: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			next := &fakeTokenStore{verifyErr: tc.verifyErr, principal: Principal{TenantID: "t1"}}
			store := NewInstrumentedTokenStore(next, tp)

			_, _ = store.VerifyToken(context.Background(), "kurra_tok_x")

			ended := recorder.Ended()
			span := ended[len(ended)-1]
			if span.Name() != "auth.verify_token" {
				t.Fatalf("span name = %q, want auth.verify_token", span.Name())
			}
			var outcome string
			for _, attr := range span.Attributes() {
				if string(attr.Key) == "auth.outcome" {
					outcome = attr.Value.AsString()
				}
			}
			if outcome != tc.wantOutcome {
				t.Errorf("auth.outcome = %q, want %q", outcome, tc.wantOutcome)
			}
			gotSpanError := span.Status().Code == codes.Error
			if gotSpanError != tc.wantSpanError {
				t.Errorf("span marked as error = %v, want %v", gotSpanError, tc.wantSpanError)
			}
		})
	}
}
