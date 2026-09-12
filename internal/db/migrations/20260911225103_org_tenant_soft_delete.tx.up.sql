-- Soft delete for Organization/Tenant. Deleting either through the new
-- CRUD API (see the architecture doc's "Extending kurra" section) must
-- be reversible and preserve history for audit/billing — the existing
-- hard-delete cascade (organizations -> tenants ON DELETE CASCADE) stays
-- in the schema unchanged, but the application-facing DELETE now marks
-- deleted_at instead of removing the row. On its own branch, merged
-- before the application code that reads/writes deleted_at (see
-- CLAUDE.md's migration-isolation rule) — additive only, safe to run
-- alone since nothing references the new columns/indexes yet.

ALTER TABLE organizations ADD COLUMN deleted_at timestamptz NULL;
ALTER TABLE tenants       ADD COLUMN deleted_at timestamptz NULL;

-- A slug freed by a soft delete must become reusable — replace the
-- plain UNIQUE constraints (both from earlier migrations: tenants' from
-- 20260827120000_core, organizations' from 20260828081546_organizations)
-- with partial unique indexes scoped to live rows only.
ALTER TABLE organizations DROP CONSTRAINT organizations_slug_key;
ALTER TABLE tenants       DROP CONSTRAINT tenants_slug_key;

CREATE UNIQUE INDEX organizations_slug_active_key ON organizations (slug) WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX tenants_slug_active_key       ON tenants (slug)       WHERE deleted_at IS NULL;

-- Every store method this plan adds filters `deleted_at IS NULL`
-- (GetOrganization/GetTenant/GetTenantBySlug/CountTenants*/
-- ListOrganizationsForUser) — a partial index keyed the same way keeps
-- that filter cheap instead of falling back to a sequential scan.
CREATE INDEX tenants_organization_id_active_idx ON tenants (organization_id) WHERE deleted_at IS NULL;
