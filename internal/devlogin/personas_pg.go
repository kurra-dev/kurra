package devlogin

import (
	"context"

	"github.com/uptrace/bun"
)

// PGPersonaStore lists personas straight from the tenancy tables: every
// membership of a persona user (or the fixed dev login user).
type PGPersonaStore struct {
	DB *bun.DB
}

// The org role comes from the enterprise org_memberships table, which a
// database the enterprise build never touched doesn't have; the two
// queries differ only by that join.
const (
	personasSelect = `
SELECT u.id AS user_id, u.email, t.id AS tenant_id, t.slug AS tenant_slug,
       t.name AS tenant_name, o.name AS org_name, r.name AS role_name, r.is_system`
	personasFrom = `
FROM memberships m
JOIN users u ON u.id = m.user_id
JOIN tenants t ON t.id = m.tenant_id AND t.deleted_at IS NULL
JOIN organizations o ON o.id = t.organization_id AND o.deleted_at IS NULL
JOIN roles r ON r.id = m.role_id`
	personasWhere = `
WHERE u.email LIKE ? OR u.email = ?
ORDER BY o.name, t.name, r.is_system DESC, r.name, u.email`

	listPersonasQuery         = personasSelect + `, ''::text AS org_role` + personasFrom + personasWhere
	listPersonasWithOrgsQuery = personasSelect + `, COALESCE(om.role, '') AS org_role` + personasFrom + `
LEFT JOIN org_memberships om ON om.user_id = u.id AND om.organization_id = o.id` + personasWhere
)

func (s PGPersonaStore) ListPersonas(ctx context.Context) ([]Persona, error) {
	var hasOrgRoles bool
	if err := s.DB.NewRaw(`SELECT to_regclass('org_memberships') IS NOT NULL`).Scan(ctx, &hasOrgRoles); err != nil {
		return nil, err
	}
	query := listPersonasQuery
	if hasOrgRoles {
		query = listPersonasWithOrgsQuery
	}

	var out []Persona
	if err := s.DB.NewRaw(query, "%"+PersonaEmailSuffix, Username).Scan(ctx, &out); err != nil {
		return nil, err
	}
	return out, nil
}
