SET statement_timeout = 0;

-- A soft-deleted tenant keeps its slug, so it can always be restored; the
-- slug is freed only when the tenant is purged (its row deleted).
-- purge_started_at is the mark a purge sets before it deletes the tenant's
-- stored content: a tenant with the mark cannot be restored, so a restore
-- cannot race the delete.
ALTER TABLE tenants ADD COLUMN purge_started_at timestamptz NULL;
ALTER TABLE tenants ADD CONSTRAINT tenants_purge_requires_deleted
    CHECK (purge_started_at IS NULL OR deleted_at IS NOT NULL);

-- Slugs that live and deleted tenants already share: the live tenant (else
-- the most recently deleted one) keeps the slug, every other row gets the
-- id appended so the unique index below can be built. Renamed rows are all
-- deleted tenants, so no live tenant changes address.
WITH ranked AS (
    SELECT id,
           row_number() OVER (
               PARTITION BY slug
               ORDER BY (deleted_at IS NULL) DESC, deleted_at DESC NULLS LAST, created_at DESC, id
           ) AS rn
    FROM tenants
)
UPDATE tenants t
SET slug = left(t.slug, 50) || '-del-' || left(replace(t.id::text, '-', ''), 8)
FROM ranked r
WHERE r.id = t.id AND r.rn > 1;

DROP INDEX tenants_slug_active_key;
CREATE UNIQUE INDEX tenants_slug_key ON tenants (slug);
