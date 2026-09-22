package auth

import (
	"context"
	"errors"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

// NewInstrumentedTokenStore wraps next with an OpenTelemetry span around
// every CreateToken/VerifyToken/RevokeToken/ListTokens call, then
// delegates to next unchanged — same "wrap the interface once, cover
// every implementation" shape as storage.NewInstrumentedStore. Every
// with*Auth path (internal/api/auth_middleware.go) calls VerifyToken on
// literally every bearer-token request, so this is kurra's hottest
// authentication call site; its span carries no token material, only an
// outcome. tp is never nil in practice — cmd/kurra always passes
// internal/observability.Providers.TracerProvider, a genuine no-op when
// tracing is disabled, so every call here is unconditional and free in
// that case.
func NewInstrumentedTokenStore(next TokenStore, tp trace.TracerProvider) TokenStore {
	return &instrumentedTokenStore{next: next, tracer: tp.Tracer("kurra/auth")}
}

type instrumentedTokenStore struct {
	next   TokenStore
	tracer trace.Tracer
}

var _ TokenStore = (*instrumentedTokenStore)(nil)

func (s *instrumentedTokenStore) CreateToken(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string) (Token, error) {
	ctx, span := s.tracer.Start(ctx, "auth.create_token", trace.WithAttributes(
		attribute.String("tenant_id", tenantID),
		attribute.String("role", string(role)),
	))
	defer span.End()

	token, err := s.next.CreateToken(ctx, tenantID, name, role, createdBy)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	return token, err
}

// VerifyToken spans every call but only marks the span as an error for a
// genuine Store failure (a DB outage) — an ErrInvalidToken result is a
// normal, expected outcome for a malformed/expired/guessed token, the
// same "only a 5xx is a span error, not a 4xx" convention otelgin itself
// follows, not a failure worth polluting an error-rate view over. The
// outcome (valid/invalid) is always an attribute either way, so it's
// still fully visible per-trace and aggregable.
func (s *instrumentedTokenStore) VerifyToken(ctx context.Context, plaintext string) (Principal, error) {
	ctx, span := s.tracer.Start(ctx, "auth.verify_token")
	defer span.End()

	principal, err := s.next.VerifyToken(ctx, plaintext)
	switch {
	case errors.Is(err, ErrInvalidToken):
		span.SetAttributes(attribute.String("auth.outcome", "invalid"))
	case err != nil:
		span.SetAttributes(attribute.String("auth.outcome", "error"))
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	default:
		span.SetAttributes(
			attribute.String("auth.outcome", "valid"),
			attribute.String("tenant_id", principal.TenantID),
		)
	}
	return principal, err
}

func (s *instrumentedTokenStore) RevokeToken(ctx context.Context, tenantID, id string) error {
	ctx, span := s.tracer.Start(ctx, "auth.revoke_token", trace.WithAttributes(attribute.String("tenant_id", tenantID)))
	defer span.End()

	err := s.next.RevokeToken(ctx, tenantID, id)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	return err
}

func (s *instrumentedTokenStore) ListTokens(ctx context.Context, tenantID string, filter TokenListFilter) (TokenPage, error) {
	ctx, span := s.tracer.Start(ctx, "auth.list_tokens", trace.WithAttributes(attribute.String("tenant_id", tenantID)))
	defer span.End()

	page, err := s.next.ListTokens(ctx, tenantID, filter)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	} else {
		span.SetAttributes(attribute.Int("auth.token_count", len(page.Records)))
	}
	return page, err
}

func (s *instrumentedTokenStore) LastUsedForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error) {
	ctx, span := s.tracer.Start(ctx, "auth.last_used_for_users", trace.WithAttributes(attribute.String("tenant_id", tenantID)))
	defer span.End()

	out, err := s.next.LastUsedForUsers(ctx, tenantID, userIDs)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	return out, err
}
