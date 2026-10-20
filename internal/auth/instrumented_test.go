package auth

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strconv"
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

// graduationFakeTokenStore is a small stateful in-memory TokenStore —
// unlike fakeTokenStore above, ListTokens/RevokeToken/CreateToken here
// actually track state, since TestNewInstrumentedTokenStore_
// BootstrapGraduation needs a live token to disappear from ListTokens
// once maybeGraduateBootstrapToken revokes it.
type graduationFakeTokenStore struct {
	tokens  []Token
	nextID  int
	revoked map[string]bool
}

func (s *graduationFakeTokenStore) CreateToken(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string) (Token, error) {
	s.nextID++
	id := "tok" + strconv.Itoa(s.nextID)
	token := Token{ID: id, TenantID: tenantID, Name: name, Role: role, CreatedBy: createdBy}
	s.tokens = append(s.tokens, token)
	return token, nil
}

func (s *graduationFakeTokenStore) VerifyToken(ctx context.Context, plaintext string) (Principal, error) {
	return Principal{}, ErrInvalidToken
}

func (s *graduationFakeTokenStore) RevokeToken(ctx context.Context, tenantID, id string) error {
	if s.revoked == nil {
		s.revoked = make(map[string]bool)
	}
	s.revoked[id] = true
	return nil
}

func (s *graduationFakeTokenStore) ListTokens(ctx context.Context, tenantID string, filter TokenListFilter) (TokenPage, error) {
	var live []Token
	for _, t := range s.tokens {
		if t.TenantID == tenantID && !s.revoked[t.ID] {
			live = append(live, t)
		}
	}
	return TokenPage{Records: live}, nil
}

func (s *graduationFakeTokenStore) LastUsedForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error) {
	return nil, nil
}

// TestNewInstrumentedTokenStore_BootstrapGraduation asserts the exact
// scenario BootstrapTokenName/maybeGraduateBootstrapToken exist for: a
// tenant's unattributed bootstrap-admin token gets auto-revoked (and an
// audit event recorded) the moment a real, attributed admin token is
// created for that same tenant — but never for a non-admin token, and
// never for a different tenant's bootstrap token.
func TestNewInstrumentedTokenStore_BootstrapGraduation(t *testing.T) {
	tp := sdktrace.NewTracerProvider()
	defer func() { _ = tp.Shutdown(context.Background()) }()
	ctx := context.Background()

	next := &graduationFakeTokenStore{}
	auditStore := &recordingAuditStore{}
	auditLogger := audit.NewLogger(slog.New(slog.NewTextHandler(io.Discard, nil)), auditStore)
	store := NewInstrumentedTokenStore(next, tp, auditLogger)

	bootstrapT1, err := next.CreateToken(ctx, "t1", BootstrapTokenName, tenancy.RoleAdmin, "")
	if err != nil {
		t.Fatalf("seed bootstrap token for t1: %v", err)
	}
	bootstrapT2, err := next.CreateToken(ctx, "t2", BootstrapTokenName, tenancy.RoleAdmin, "")
	if err != nil {
		t.Fatalf("seed bootstrap token for t2: %v", err)
	}

	// A non-admin attributed token must never trigger graduation.
	if _, err := store.CreateToken(ctx, "t1", "ci", tenancy.RolePublisher, "user-1"); err != nil {
		t.Fatalf("CreateToken (publisher): %v", err)
	}
	if page, _ := next.ListTokens(ctx, "t1", TokenListFilter{}); len(page.Records) != 2 {
		t.Fatalf("t1 tokens after publisher token = %d, want 2 (bootstrap untouched)", len(page.Records))
	}

	// The real trigger: an attributed admin token for t1.
	if _, err := store.CreateToken(ctx, "t1", "real-admin", tenancy.RoleAdmin, "user-1"); err != nil {
		t.Fatalf("CreateToken (admin): %v", err)
	}

	page, err := next.ListTokens(ctx, "t1", TokenListFilter{})
	if err != nil {
		t.Fatalf("ListTokens t1: %v", err)
	}
	for _, tok := range page.Records {
		if tok.ID == bootstrapT1.ID {
			t.Fatalf("t1's bootstrap token is still live after a real admin token was created")
		}
	}

	// t2's bootstrap token must be completely unaffected.
	page2, err := next.ListTokens(ctx, "t2", TokenListFilter{})
	if err != nil {
		t.Fatalf("ListTokens t2: %v", err)
	}
	if len(page2.Records) != 1 || page2.Records[0].ID != bootstrapT2.ID {
		t.Fatalf("t2 tokens = %+v, want only its untouched bootstrap token", page2.Records)
	}

	if len(auditStore.events) != 1 || auditStore.events[0].Action != audit.ActionTokenRevoke || auditStore.events[0].TenantID != "t1" || auditStore.events[0].Actor != "system" {
		t.Fatalf("audit events = %+v, want exactly one token.revoke for t1 by system", auditStore.events)
	}

	// Idempotent: creating a second real admin token afterward must not
	// error or record a second revoke — there's nothing left to graduate.
	if _, err := store.CreateToken(ctx, "t1", "another-admin", tenancy.RoleAdmin, "user-2"); err != nil {
		t.Fatalf("CreateToken (second admin): %v", err)
	}
	if len(auditStore.events) != 1 {
		t.Fatalf("audit events after second admin token = %d, want still 1", len(auditStore.events))
	}
}

func TestNewInstrumentedTokenStore_PassThrough(t *testing.T) {
	tp := sdktrace.NewTracerProvider()
	defer func() { _ = tp.Shutdown(context.Background()) }()

	next := &fakeTokenStore{principal: Principal{TenantID: "t1"}}
	store := NewInstrumentedTokenStore(next, tp, nil)

	ctx := context.Background()
	token, err := store.CreateToken(ctx, "t1", "ci", tenancy.RolePublisher, "")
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
		token, err := expirer.CreateTokenWithExpiry(context.Background(), "t1", "ci", tenancy.RolePublisher, "", expiresAt)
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
		if _, err := expirer.CreateTokenWithExpiry(context.Background(), "t1", "ci", tenancy.RolePublisher, "", expiresAt); err == nil {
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

type countingTokenStore struct {
	fakeTokenStore
	verifyCalls int
}

func (s *countingTokenStore) VerifyToken(ctx context.Context, plaintext string) (Principal, error) {
	s.verifyCalls++
	return s.fakeTokenStore.VerifyToken(ctx, plaintext)
}

// A token without the kurra prefix is refused before the wrapped store (and
// so the database) is reached, and without an audit write.
func TestNewInstrumentedTokenStore_VerifyTokenWithoutPrefix(t *testing.T) {
	next := &countingTokenStore{fakeTokenStore: fakeTokenStore{principal: Principal{TenantID: "t1"}}}
	auditStore := &recordingAuditStore{}
	auditLogger := audit.NewLogger(slog.New(slog.NewTextHandler(io.Discard, nil)), auditStore)
	store := NewInstrumentedTokenStore(next, sdktrace.NewTracerProvider(), auditLogger)

	for _, token := range []string{"", "cg_0123456789abcdef", "ghp_abc", "kurra", "Kurra_abc", " kurra_abc"} {
		if _, err := store.VerifyToken(context.Background(), token); !errors.Is(err, ErrInvalidToken) {
			t.Errorf("VerifyToken(%q) error = %v, want ErrInvalidToken", token, err)
		}
	}
	if next.verifyCalls != 0 {
		t.Errorf("wrapped store reached %d times, want 0", next.verifyCalls)
	}
	if len(auditStore.events) != 0 {
		t.Errorf("recorded %d audit events, want 0: %+v", len(auditStore.events), auditStore.events)
	}

	if _, err := store.VerifyToken(context.Background(), "kurra_abc"); err != nil {
		t.Fatalf("VerifyToken(kurra_abc) error = %v, want nil", err)
	}
	if next.verifyCalls != 1 {
		t.Errorf("wrapped store reached %d times for a prefixed token, want 1", next.verifyCalls)
	}
}
