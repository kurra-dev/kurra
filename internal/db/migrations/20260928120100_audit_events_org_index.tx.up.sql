SET statement_timeout = 0;

-- Shape audit.Store.ListForOrganization's query needs: organization-scoped
-- rows (tenant_id = '') in created_at order, for a given organization_id.
-- Partial (WHERE tenant_id = '') rather than a plain (organization_id,
-- created_at) index: the overwhelming majority of rows are tenant-scoped
-- (tenant_id != ''), so this stays small and cheap to maintain instead of
-- indexing every row on a column ListForTenant's own query path never
-- filters by.
CREATE INDEX idx_audit_events_org_created ON audit_events (organization_id, created_at)
    WHERE tenant_id = '';
