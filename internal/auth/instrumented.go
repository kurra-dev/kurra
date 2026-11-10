package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/pagination"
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
//
// auditLogger, when non-nil, additionally records an ActionAuthFailure
// event on every ErrInvalidToken outcome — see VerifyToken's own doc for
// why this chokepoint, not each with*Auth middleware individually, is
// where that lives. Pass nil to keep today's span-only behavior (e.g. in
// a test that doesn't care about auditing).
func NewInstrumentedTokenStore(next TokenStore, tp trace.TracerProvider, auditLogger *audit.Logger) TokenStore {
	return &instrumentedTokenStore{next: next, tracer: tp.Tracer("kurra/auth"), audit: auditLogger}
}

type instrumentedTokenStore struct {
	next   TokenStore
	tracer trace.Tracer
	audit  *audit.Logger
}

var _ TokenStore = (*instrumentedTokenStore)(nil)
var _ TokenExpirer = (*instrumentedTokenStore)(nil)
var _ ScopedTokenCreator = (*instrumentedTokenStore)(nil)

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
	} else {
		s.maybeGraduateBootstrapToken(ctx, tenantID, token)
	}
	return token, err
}

// CreateTokenWithExpiry implements auth.TokenExpirer by forwarding to
// next if next implements it too — true for every real TokenStore
// (postgres.Store), false only for a hand-rolled test fake that hasn't
// added it. NewInstrumentedTokenStore itself always satisfies
// TokenExpirer at compile time regardless, since a caller reaches this
// capability through the wrapper, not the concrete store underneath.
func (s *instrumentedTokenStore) CreateTokenWithExpiry(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string, expiresAt time.Time) (Token, error) {
	expirer, ok := s.next.(TokenExpirer)
	if !ok {
		return Token{}, fmt.Errorf("auth: underlying token store %T does not support CreateTokenWithExpiry", s.next)
	}

	ctx, span := s.tracer.Start(ctx, "auth.create_token_with_expiry", trace.WithAttributes(
		attribute.String("tenant_id", tenantID),
		attribute.String("role", string(role)),
	))
	defer span.End()

	token, err := expirer.CreateTokenWithExpiry(ctx, tenantID, name, role, createdBy, expiresAt)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	} else {
		s.maybeGraduateBootstrapToken(ctx, tenantID, token)
	}
	return token, err
}

// CreateScopedToken implements ScopedTokenCreator by forwarding to next if
// next implements it too, like CreateTokenWithExpiry above.
func (s *instrumentedTokenStore) CreateScopedToken(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string, expiresAt *time.Time, scope TokenScope) (Token, error) {
	creator, ok := s.next.(ScopedTokenCreator)
	if !ok {
		return Token{}, fmt.Errorf("auth: underlying token store %T does not support CreateScopedToken", s.next)
	}

	ctx, span := s.tracer.Start(ctx, "auth.create_scoped_token", trace.WithAttributes(
		attribute.String("tenant_id", tenantID),
		attribute.String("role", string(role)),
		attribute.Int("permissions", len(scope.Permissions)),
	))
	defer span.End()

	token, err := creator.CreateScopedToken(ctx, tenantID, name, role, createdBy, expiresAt, scope)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	} else {
		s.maybeGraduateBootstrapToken(ctx, tenantID, token)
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
//
// An ErrInvalidToken outcome also records an ActionAuthFailure audit
// event when auditLogger is configured (PCI-DSS 10.2.4) — this is the
// single chokepoint every bearer-token-authenticated request across
// every ecosystem (npm, the admin API, ...) flows through, so it's where
// an invalid/expired/revoked token gets logged once rather than at each
// with*Auth middleware individually. Actor/TenantID are unknown at this
// point (that's exactly why the attempt is worth logging) and left
// empty; Metadata carries no request-origin context here since this
// layer only receives a bare context.Context, not the *gin.Context a
// client IP/route would come from — never the presented token itself.
func (s *instrumentedTokenStore) VerifyToken(ctx context.Context, plaintext string) (Principal, error) {
	ctx, span := s.tracer.Start(ctx, "auth.verify_token")
	defer span.End()

	// Not a kurra token: refused without a lookup or an audit write.
	if !HasTokenPrefix(plaintext) {
		span.SetAttributes(attribute.String("auth.outcome", "invalid"))
		return Principal{}, ErrInvalidToken
	}

	principal, err := s.next.VerifyToken(ctx, plaintext)
	switch {
	case errors.Is(err, ErrInvalidToken):
		span.SetAttributes(attribute.String("auth.outcome", "invalid"))
		if s.audit != nil {
			_ = s.audit.Record(ctx, audit.Event{
				Action:   audit.ActionAuthFailure,
				Metadata: map[string]any{"method": "token", "reason": "invalid_or_revoked"},
			})
		}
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

// CountTokens forwards to the wrapped store when it can count, so wrapping a
// store does not hide the capability.
func (s *instrumentedTokenStore) CountTokens(ctx context.Context, tenantID string) (int, error) {
	counter, ok := s.next.(TokenCounter)
	if !ok {
		return 0, ErrCountUnsupported
	}
	return counter.CountTokens(ctx, tenantID)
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

// maybeGraduateBootstrapToken auto-revokes tenantID's bootstrap-admin
// token (see BootstrapTokenName's doc) the moment a real admin token
// exists to take over — created is that just-minted token. Best-effort:
// any failure here (lookup or revoke) is swallowed rather than surfaced,
// since it must never turn a caller's successful CreateToken/
// CreateTokenWithExpiry into a failed request over unrelated cleanup.
// Runs on every admin-role token creation, but is a cheap single-page
// no-op past the first time it actually finds and revokes something —
// findLiveBootstrapToken keeps looking only for as long as a live
// bootstrap-admin row keeps existing.
//
// Deliberately narrow: this only fires for a new *token*. An admin who
// arrives solely through a membership grant (e.g. a GitHub OAuth invite,
// see cmd/devseed's githubInviteLogin for the equivalent local-dev path)
// never calls CreateToken, so that path doesn't graduate the bootstrap
// token here — it's still bounded by that token's own expiry instead.
func (s *instrumentedTokenStore) maybeGraduateBootstrapToken(ctx context.Context, tenantID string, created Token) {
	if created.CreatedBy == "" || created.Role != tenancy.RoleAdmin {
		return
	}

	bootstrapToken, found, err := s.findLiveBootstrapToken(ctx, tenantID)
	if err != nil || !found {
		return
	}
	if err := s.next.RevokeToken(ctx, tenantID, bootstrapToken.ID); err != nil {
		return
	}
	if s.audit != nil {
		_ = s.audit.Record(ctx, audit.Event{
			Actor:    "system",
			Action:   audit.ActionTokenRevoke,
			TenantID: tenantID,
			Metadata: map[string]any{
				"token_id":               bootstrapToken.ID,
				"name":                   bootstrapToken.Name,
				"reason":                 "bootstrap_superseded",
				"superseded_by_token_id": created.ID,
			},
		})
	}
}

// findLiveBootstrapToken paginates tenantID's live tokens (ListTokens
// already excludes revoked/expired ones) looking for the one named
// BootstrapTokenName with no attributed user. No dedicated store method
// for this exists, and deliberately isn't added — see TokenExpirer's own
// doc on why a new required TokenStore method is avoided where an
// existing one already suffices.
func (s *instrumentedTokenStore) findLiveBootstrapToken(ctx context.Context, tenantID string) (Token, bool, error) {
	cursor := ""
	for {
		page, err := s.next.ListTokens(ctx, tenantID, TokenListFilter{Limit: pagination.MaxLimit, Cursor: cursor})
		if err != nil {
			return Token{}, false, err
		}
		for _, t := range page.Records {
			if t.Name == BootstrapTokenName && t.CreatedBy == "" && t.ServicePrincipalID == "" {
				return t, true, nil
			}
		}
		if !page.HasMore {
			return Token{}, false, nil
		}
		cursor = page.NextCursor
	}
}
