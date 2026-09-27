-- organizations.slug was never looked up by key (unlike tenants.slug,
-- resolved via GetTenantBySlug for bootstrap/dev-login, and the
-- apt-upstream slug, resolved per-request) — organizations are always
-- addressed by id. Dropping it removes a column carrying an immutability
-- rule with no functional reader. See internal/org.Organization.

ALTER TABLE organizations DROP COLUMN slug;
