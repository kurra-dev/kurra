SET statement_timeout = 0;

-- A purged registry's objects were deleted but its catalog rows were kept, so
-- the catalog listed packages with no content. Drop the rows of every registry
-- whose purge finished.
DELETE FROM cached_artifacts c
 USING registries r
 WHERE r.content_deleted_at IS NOT NULL
   AND c.tenant_id = r.tenant_id
   AND starts_with(c.storage_key, r.id::text || '/');
