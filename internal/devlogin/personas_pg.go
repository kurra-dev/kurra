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

const listPersonasQuery = `
SELECT u.id AS user_id, u.email, t.id AS tenant_id, t.slug AS tenant_slug,
       t.name AS tenant_name, o.name AS org_name, r.name AS role_name, r.is_system
FROM memberships m
JOIN users u ON u.id = m.user_id
JOIN tenants t ON t.id = m.tenant_id AND t.deleted_at IS NULL
JOIN organizations o ON o.id = t.organization_id AND o.deleted_at IS NULL
JOIN roles r ON r.id = m.role_id
WHERE u.email LIKE ? OR u.email = ?
ORDER BY o.name, t.name, r.is_system DESC, r.name, u.email`

func (s PGPersonaStore) ListPersonas(ctx context.Context) ([]Persona, error) {
	var out []Persona
	if err := s.DB.NewRaw(listPersonasQuery, "%"+PersonaEmailSuffix, Username).Scan(ctx, &out); err != nil {
		return nil, err
	}
	return out, nil
}
