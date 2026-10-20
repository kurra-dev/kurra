package session

import (
	"context"
	"errors"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/auth"
)

// NewInstrumentedStore wraps next with an OpenTelemetry span around every
// Store method call, then delegates to next
// unchanged — covers whichever backend is wired in (internal/session/
// postgres, enterprise/session/valkey) uniformly, same "wrap the
// interface once" shape as storage.NewInstrumentedStore/auth.
// NewInstrumentedTokenStore. Verify runs on every cookie-authenticated
// (web console) request — kurra's other hottest auth call site alongside
// auth.TokenStore.VerifyToken. tp is never nil in practice — cmd/kurra
// always passes internal/observability.Providers.TracerProvider.
func NewInstrumentedStore(next Store, tp trace.TracerProvider) Store {
	return &instrumentedStore{next: next, tracer: tp.Tracer("kurra/session")}
}

type instrumentedStore struct {
	next   Store
	tracer trace.Tracer
}

var (
	_ Store          = (*instrumentedStore)(nil)
	_ DerivedCreator = (*instrumentedStore)(nil)
)

// SessionsInTable forwards TableBacked to the wrapped store.
func (s *instrumentedStore) SessionsInTable() bool { return InTable(s.next) }

func (s *instrumentedStore) Create(ctx context.Context, userID, tenantID, userAgent, ip string, maxLifetime, idleTimeout time.Duration, authTime time.Time) (string, Session, error) {
	ctx, span := s.tracer.Start(ctx, "session.create", trace.WithAttributes(attribute.String("tenant_id", tenantID)))
	defer span.End()

	plaintext, sess, err := s.next.Create(ctx, userID, tenantID, userAgent, ip, maxLifetime, idleTimeout, authTime)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	return plaintext, sess, err
}

// CreateDerived forwards DerivedCreator to the wrapped store.
func (s *instrumentedStore) CreateDerived(ctx context.Context, userID, tenantID, userAgent, ip string, maxLifetime, idleTimeout time.Duration, origin Origin) (string, Session, error) {
	dc, ok := s.next.(DerivedCreator)
	if !ok {
		return "", Session{}, ErrLineageUnsupported
	}
	ctx, span := s.tracer.Start(ctx, "session.create_derived", trace.WithAttributes(attribute.String("tenant_id", tenantID)))
	defer span.End()

	plaintext, sess, err := dc.CreateDerived(ctx, userID, tenantID, userAgent, ip, maxLifetime, idleTimeout, origin)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	return plaintext, sess, err
}

// Verify only marks the span as an error for a genuine Store failure — an
// ErrInvalidSession result (expired, revoked, or simply garbage) is a
// normal, expected outcome, same "4xx isn't a span error" posture as
// auth.instrumentedTokenStore.VerifyToken.
func (s *instrumentedStore) Verify(ctx context.Context, plaintext string) (auth.Principal, error) {
	ctx, span := s.tracer.Start(ctx, "session.verify")
	defer span.End()

	principal, err := s.next.Verify(ctx, plaintext)
	switch {
	case errors.Is(err, ErrInvalidSession):
		span.SetAttributes(attribute.String("session.outcome", "invalid"))
	case err != nil:
		span.SetAttributes(attribute.String("session.outcome", "error"))
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	default:
		span.SetAttributes(
			attribute.String("session.outcome", "valid"),
			attribute.String("tenant_id", principal.TenantID),
		)
	}
	return principal, err
}

func (s *instrumentedStore) Revoke(ctx context.Context, plaintext string) error {
	ctx, span := s.tracer.Start(ctx, "session.revoke")
	defer span.End()

	err := s.next.Revoke(ctx, plaintext)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	return err
}

func (s *instrumentedStore) RevokeAllForUser(ctx context.Context, userID string) error {
	ctx, span := s.tracer.Start(ctx, "session.revoke_all_for_user")
	defer span.End()

	err := s.next.RevokeAllForUser(ctx, userID)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	return err
}

func (s *instrumentedStore) RevokeAllForUserInTenant(ctx context.Context, userID, tenantID string) error {
	ctx, span := s.tracer.Start(ctx, "session.revoke_all_for_user_in_tenant")
	defer span.End()

	err := s.next.RevokeAllForUserInTenant(ctx, userID, tenantID)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	return err
}

func (s *instrumentedStore) ListSessionsForUser(ctx context.Context, userID string) ([]Session, error) {
	ctx, span := s.tracer.Start(ctx, "session.list_for_user")
	defer span.End()

	sessions, err := s.next.ListSessionsForUser(ctx, userID)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	return sessions, err
}

func (s *instrumentedStore) RevokeByID(ctx context.Context, id string) error {
	ctx, span := s.tracer.Start(ctx, "session.revoke_by_id")
	defer span.End()

	err := s.next.RevokeByID(ctx, id)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	return err
}

func (s *instrumentedStore) RevokeAllForUserExcept(ctx context.Context, userID, exceptID string) error {
	ctx, span := s.tracer.Start(ctx, "session.revoke_all_for_user_except")
	defer span.End()

	err := s.next.RevokeAllForUserExcept(ctx, userID, exceptID)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	return err
}

func (s *instrumentedStore) LastSeenForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error) {
	ctx, span := s.tracer.Start(ctx, "session.last_seen_for_users", trace.WithAttributes(attribute.String("tenant_id", tenantID)))
	defer span.End()

	out, err := s.next.LastSeenForUsers(ctx, tenantID, userIDs)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	return out, err
}
