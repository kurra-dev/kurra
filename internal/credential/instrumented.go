package credential

import (
	"context"
	"errors"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// NewInstrumentedStore wraps next with an OpenTelemetry span around every
// Store method, then delegates to next unchanged — same "wrap the
// interface once" shape as storage.NewInstrumentedStore/auth.
// NewInstrumentedTokenStore. GetCredential (lookup + decrypt) runs on
// every credential-bearing upstream fetch — cache.Gateway.
// ResolveCredential calls it inline on the cache-miss path — so its span
// duration includes the AES-GCM decrypt, not just the row lookup. Never
// carries the secret/username in an attribute — a span attribute is
// exported to whatever backend tracing points at, and a credential's
// plaintext must never leave this process's own memory that way. tp is
// never nil in practice — cmd/kurra always passes internal/
// observability.Providers.TracerProvider.
func NewInstrumentedStore(next Store, tp trace.TracerProvider) Store {
	return &instrumentedStore{next: next, tracer: tp.Tracer("kurra/credential")}
}

type instrumentedStore struct {
	next   Store
	tracer trace.Tracer
}

var _ Store = (*instrumentedStore)(nil)

func (s *instrumentedStore) SetCredential(ctx context.Context, tenantID, ecosystem, upstreamID, scheme, username, secret string) (Credential, error) {
	ctx, span := s.tracer.Start(ctx, "credential.set", trace.WithAttributes(
		attribute.String("tenant_id", tenantID),
		attribute.String("ecosystem", ecosystem),
	))
	defer span.End()

	cred, err := s.next.SetCredential(ctx, tenantID, ecosystem, upstreamID, scheme, username, secret)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	return cred, err
}

func (s *instrumentedStore) GetCredential(ctx context.Context, tenantID, ecosystem, upstreamID string) (Resolved, error) {
	ctx, span := s.tracer.Start(ctx, "credential.get", trace.WithAttributes(
		attribute.String("tenant_id", tenantID),
		attribute.String("ecosystem", ecosystem),
	))
	defer span.End()

	resolved, err := s.next.GetCredential(ctx, tenantID, ecosystem, upstreamID)
	switch {
	case errors.Is(err, ErrNotFound):
		span.SetAttributes(attribute.String("credential.outcome", "not_found"))
	case err != nil:
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	default:
		span.SetAttributes(attribute.String("credential.outcome", "found"))
	}
	return resolved, err
}

func (s *instrumentedStore) ListCredentials(ctx context.Context, tenantID string, filter ListFilter) (CredentialPage, error) {
	ctx, span := s.tracer.Start(ctx, "credential.list", trace.WithAttributes(attribute.String("tenant_id", tenantID)))
	defer span.End()

	page, err := s.next.ListCredentials(ctx, tenantID, filter)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	} else {
		span.SetAttributes(attribute.Int("credential.count", len(page.Records)))
	}
	return page, err
}

func (s *instrumentedStore) DeleteCredential(ctx context.Context, tenantID, id string) error {
	ctx, span := s.tracer.Start(ctx, "credential.delete", trace.WithAttributes(attribute.String("tenant_id", tenantID)))
	defer span.End()

	err := s.next.DeleteCredential(ctx, tenantID, id)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	return err
}
