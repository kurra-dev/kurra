package rbac

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// NewInstrumentedStore wraps next with an OpenTelemetry span around every
// Store method, then delegates to next unchanged — same "wrap the
// interface once" shape as storage.NewInstrumentedStore/auth.
// NewInstrumentedTokenStore/session.NewInstrumentedStore.
// PermissionsForRole/ResolveRoleForTenant/GetSystemRoleByName sit right
// after every token/session verification on the with*Auth choke point
// (internal/api/permissions.go's PermissionResolver, cached 30s — see
// its doc — so this is a per-role-per-TTL DB hit, not per-request, but
// still worth its own span on a miss); the rest are admin-console role
// management, lower traffic but no less worth being visible when they're
// slow or fail. tp is never nil in practice — cmd/kurra always passes
// internal/observability.Providers.TracerProvider.
func NewInstrumentedStore(next Store, tp trace.TracerProvider) Store {
	return &instrumentedStore{next: next, tracer: tp.Tracer("kurra/rbac")}
}

type instrumentedStore struct {
	next   Store
	tracer trace.Tracer
}

var _ Store = (*instrumentedStore)(nil)

func (s *instrumentedStore) end(span trace.Span, err error) error {
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	span.End()
	return err
}

func (s *instrumentedStore) GetSystemRoleByName(ctx context.Context, name string) (Role, error) {
	ctx, span := s.tracer.Start(ctx, "rbac.get_system_role_by_name", trace.WithAttributes(attribute.String("rbac.role_name", name)))
	role, err := s.next.GetSystemRoleByName(ctx, name)
	return role, s.end(span, err)
}

func (s *instrumentedStore) ResolveRoleForTenant(ctx context.Context, tenantID, name string) (Role, error) {
	ctx, span := s.tracer.Start(ctx, "rbac.resolve_role_for_tenant", trace.WithAttributes(
		attribute.String("tenant_id", tenantID),
		attribute.String("rbac.role_name", name),
	))
	role, err := s.next.ResolveRoleForTenant(ctx, tenantID, name)
	return role, s.end(span, err)
}

func (s *instrumentedStore) PermissionsForRole(ctx context.Context, roleID string) (map[string]struct{}, error) {
	ctx, span := s.tracer.Start(ctx, "rbac.permissions_for_role", trace.WithAttributes(attribute.String("rbac.role_id", roleID)))
	perms, err := s.next.PermissionsForRole(ctx, roleID)
	if err == nil {
		span.SetAttributes(attribute.Int("rbac.permission_count", len(perms)))
	}
	return perms, s.end(span, err)
}

func (s *instrumentedStore) ListPermissions(ctx context.Context) ([]PermissionInfo, error) {
	ctx, span := s.tracer.Start(ctx, "rbac.list_permissions")
	perms, err := s.next.ListPermissions(ctx)
	return perms, s.end(span, err)
}

func (s *instrumentedStore) ListRoles(ctx context.Context, tenantID string) ([]Role, error) {
	ctx, span := s.tracer.Start(ctx, "rbac.list_roles", trace.WithAttributes(attribute.String("tenant_id", tenantID)))
	roles, err := s.next.ListRoles(ctx, tenantID)
	return roles, s.end(span, err)
}

func (s *instrumentedStore) RoleUsageCounts(ctx context.Context, tenantID string) (map[string]RoleUsage, error) {
	ctx, span := s.tracer.Start(ctx, "rbac.role_usage_counts", trace.WithAttributes(attribute.String("tenant_id", tenantID)))
	out, err := s.next.RoleUsageCounts(ctx, tenantID)
	return out, s.end(span, err)
}

func (s *instrumentedStore) GetRole(ctx context.Context, id string) (Role, error) {
	ctx, span := s.tracer.Start(ctx, "rbac.get_role", trace.WithAttributes(attribute.String("rbac.role_id", id)))
	role, err := s.next.GetRole(ctx, id)
	return role, s.end(span, err)
}

func (s *instrumentedStore) CreateRole(ctx context.Context, tenantID, name, description string, permissionKeys []string) (Role, error) {
	ctx, span := s.tracer.Start(ctx, "rbac.create_role", trace.WithAttributes(
		attribute.String("tenant_id", tenantID),
		attribute.Int("rbac.permission_count", len(permissionKeys)),
	))
	role, err := s.next.CreateRole(ctx, tenantID, name, description, permissionKeys)
	return role, s.end(span, err)
}

func (s *instrumentedStore) UpdateRole(ctx context.Context, id, name, description string, permissionKeys []string) (Role, error) {
	ctx, span := s.tracer.Start(ctx, "rbac.update_role", trace.WithAttributes(
		attribute.String("rbac.role_id", id),
		attribute.Int("rbac.permission_count", len(permissionKeys)),
	))
	role, err := s.next.UpdateRole(ctx, id, name, description, permissionKeys)
	return role, s.end(span, err)
}

func (s *instrumentedStore) DeleteRole(ctx context.Context, id string) error {
	ctx, span := s.tracer.Start(ctx, "rbac.delete_role", trace.WithAttributes(attribute.String("rbac.role_id", id)))
	err := s.next.DeleteRole(ctx, id)
	return s.end(span, err)
}
