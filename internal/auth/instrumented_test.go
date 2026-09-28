package auth

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// recordingAuditStore is a minimal audit.Store that only needs to
// capture what Record was called with — same shape as internal/api's own
// test-only fake of the same name, duplicated here rather than exported
// from either package just for a test.
type recordingAuditStore struct {
	events []audit.Event
}

func (r *recordingAuditStore) Record(_ context.Context, e audit.Event) error {
	r.events = append(r.events, e)
	return nil
}
func (r *recordingAuditStore) ListForTenant(context.Context, string, audit.Filter) (audit.Page, error) {
	panic("not used")
}
func (r *recordingAuditStore) ListDistinctActions(context.Context, string, audit.Filter) ([]string, error) {
	panic("not used")
}
func (r *recordingAuditStore) ListForOrganization(context.Context, string, audit.Filter) (audit.Page, error) {
	panic("not used")
}
func (r *recordingAuditStore) ListForOrgTenants(context.Context, string, []string, bool, audit.Filter) (audit.Page, error) {
	panic("not used")
}
func (r *recordingAuditStore) ListDistinctActionsForOrgTenants(context.Context, string, []string, bool, audit.Filter) ([]string, error) {
	panic("not used")
}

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

// expiringFakeTokenStore additionally implements TokenExpirer — a
// second fake rather than adding the method to fakeTokenStore itself,
// so TestNewInstrumentedTokenStore_CreateTokenWithExpiry can also cover
// the "wrapped store doesn't support it" branch against the plain one.
type expiringFakeTokenStore struct {
	fakeTokenStore
}

func (s *expiringFakeTokenStore) CreateTokenWithExpiry(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string, expiresAt time.Time) (Token, error) {
	return Token{TenantID: tenantID, Name: name, Role: role, ExpiresAt: &expiresAt}, nil
}

func TestNewInstrumentedTokenStore_PassThrough(t *testing.T) {
	tp := sdktrace.NewTracerProvider()
	defer func() { _ = tp.Shutdown(context.Background()) }()

	next := &fakeTokenStore{principal: Principal{TenantID: "t1"}}
	store := NewInstrumentedTokenStore(next, tp, nil)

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

// TestNewInstrumentedTokenStore_CreateTokenWithExpiry covers both
// TokenExpirer branches: the wrapper forwards to a wrapped store that
// implements it, and returns a clear error (not a panic or a silently
// wrong result) for one that doesn't — the plain fakeTokenStore used
// throughout the rest of this file, which never got CreateTokenWithExpiry
// added to it.
func TestNewInstrumentedTokenStore_CreateTokenWithExpiry(t *testing.T) {
	tp := sdktrace.NewTracerProvider()
	defer func() { _ = tp.Shutdown(context.Background()) }()

	expiresAt := time.Now().Add(time.Hour)

	t.Run("supported", func(t *testing.T) {
		next := &expiringFakeTokenStore{}
		store := NewInstrumentedTokenStore(next, tp, nil)

		expirer, ok := store.(TokenExpirer)
		if !ok {
			t.Fatalf("instrumented store doesn't implement TokenExpirer")
		}
		token, err := expirer.CreateTokenWithExpiry(context.Background(), "t1", "ci", tenancy.RoleMember, "", expiresAt)
		if err != nil {
			t.Fatalf("CreateTokenWithExpiry: %v", err)
		}
		if token.ExpiresAt == nil || !token.ExpiresAt.Equal(expiresAt) {
			t.Fatalf("token.ExpiresAt = %v, want %v", token.ExpiresAt, expiresAt)
		}
	})

	t.Run("unsupported", func(t *testing.T) {
		next := &fakeTokenStore{}
		store := NewInstrumentedTokenStore(next, tp, nil)

		expirer, ok := store.(TokenExpirer)
		if !ok {
			t.Fatalf("instrumented store doesn't implement TokenExpirer")
		}
		if _, err := expirer.CreateTokenWithExpiry(context.Background(), "t1", "ci", tenancy.RoleMember, "", expiresAt); err == nil {
			t.Fatalf("CreateTokenWithExpiry: got nil error, want one — wrapped store doesn't support expiry")
		}
	})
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
		name            string
		verifyErr       error
		wantOutcome     string
		wantSpanError   bool
		wantAuditEvents int
	}{
		{name: "valid", verifyErr: nil, wantOutcome: "valid", wantSpanError: false, wantAuditEvents: 0},
		{name: "invalid", verifyErr: ErrInvalidToken, wantOutcome: "invalid", wantSpanError: false, wantAuditEvents: 1},
		{name: "store error", verifyErr: errors.New("db unreachable"), wantOutcome: "error", wantSpanError: true, wantAuditEvents: 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			next := &fakeTokenStore{verifyErr: tc.verifyErr, principal: Principal{TenantID: "t1"}}
			auditStore := &recordingAuditStore{}
			auditLogger := audit.NewLogger(slog.New(slog.NewTextHandler(io.Discard, nil)), auditStore)
			store := NewInstrumentedTokenStore(next, tp, auditLogger)

			_, _ = store.VerifyToken(context.Background(), "kurra_tok_x")

			if len(auditStore.events) != tc.wantAuditEvents {
				t.Fatalf("recorded %d audit events, want %d: %+v", len(auditStore.events), tc.wantAuditEvents, auditStore.events)
			}
			if tc.wantAuditEvents > 0 && auditStore.events[0].Action != audit.ActionAuthFailure {
				t.Fatalf("Action = %q, want %q", auditStore.events[0].Action, audit.ActionAuthFailure)
			}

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
