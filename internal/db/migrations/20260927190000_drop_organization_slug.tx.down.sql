-- Re-added NOT NULL/UNIQUE with no backfill, same convention as the
-- original organizations migration: no real deployed data at this stage
-- of the project to worry about.
ALTER TABLE organizations ADD COLUMN slug text NOT NULL UNIQUE;
