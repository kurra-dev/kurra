package api

import (
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// testPermissionResolver resolves the seeded system roles without a database.
func testPermissionResolver() *PermissionResolver {
	return NewPermissionResolver(rbactest.NewStore(), nil)
}

// asMember gives p the publisher role, which holds every ecosystem pull
// permission.
func asMember(p auth.Principal) auth.Principal {
	p.Role = tenancy.RolePublisher
	p.RoleID = string(tenancy.RolePublisher)
	return p
}
