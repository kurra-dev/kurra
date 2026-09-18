package api

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// NewInstrumentedOrgAccessChecker wraps next with an OpenTelemetry span
// around every CanActOnOrg call, then delegates to next unchanged — same
// "wrap the interface once" shape as storage.NewInstrumentedStore/auth.
// NewInstrumentedTokenStore. CanActOnOrg is org-scoped RBAC's own choke
// point (enterprise/orgrbac.Checker), hit on every org-admin route. tp is
// never nil in practice — cmd/kurra always passes internal/
// observability.Providers.TracerProvider.
func NewInstrumentedOrgAccessChecker(next OrgAccessChecker, tp trace.TracerProvider) OrgAccessChecker {
	if next == nil {
		return nil
	}
	return &instrumentedOrgAccessChecker{next: next, tracer: tp.Tracer("kurra/orgaccess")}
}

type instrumentedOrgAccessChecker struct {
	next   OrgAccessChecker
	tracer trace.Tracer
}

var _ OrgAccessChecker = (*instrumentedOrgAccessChecker)(nil)

func (c *instrumentedOrgAccessChecker) CanActOnOrg(ctx context.Context, principal auth.Principal, organizationID string, min tenancy.OrgRole) (bool, error) {
	ctx, span := c.tracer.Start(ctx, "orgaccess.can_act_on_org", trace.WithAttributes(
		attribute.String("organization_id", organizationID),
		attribute.String("orgaccess.min_role", string(min)),
	))
	defer span.End()

	allowed, err := c.next.CanActOnOrg(ctx, principal, organizationID, min)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	} else {
		span.SetAttributes(attribute.Bool("orgaccess.allowed", allowed))
	}
	return allowed, err
}
