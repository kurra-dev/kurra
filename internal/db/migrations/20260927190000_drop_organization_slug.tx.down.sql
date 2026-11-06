-- Restores slug as 20260911225103 left it: unique among live organizations
-- only. Existing rows get their id, which is unique.
ALTER TABLE organizations ADD COLUMN slug text;
UPDATE organizations SET slug = id::text;
ALTER TABLE organizations ALTER COLUMN slug SET NOT NULL;
CREATE UNIQUE INDEX organizations_slug_active_key ON organizations (slug) WHERE deleted_at IS NULL;
