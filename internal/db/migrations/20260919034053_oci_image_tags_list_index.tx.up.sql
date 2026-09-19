SET statement_timeout = 0;

-- Supports ociimage/postgres.Store.ListTags's keyset pagination
-- (WHERE tenant_id/ecosystem/name = ? AND (resolved_at, id) < (?, ?)
-- ORDER BY resolved_at DESC, id DESC) — a repo's tag count is genuinely
-- unbounded (a base image with thousands of CI-built tags), unlike the
-- other List* stores this migration's PR paginates, which stay cheap
-- behind their existing tenant-scoping index alone.
CREATE INDEX idx_oci_image_tags_list
    ON oci_image_tags (tenant_id, ecosystem, name, resolved_at DESC, id DESC);
