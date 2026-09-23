SET statement_timeout = 0;

-- Durable sink for internal/audit.Logger — see the product scope doc's Phase 3
-- "Audit-trail hardening" and internal/audit/postgres. tenant_id/
-- organization_id are plain text, NOT NULL DEFAULT '' rather than a
-- nullable/FK'd uuid column: an Event is frequently neither tenant- nor
-- org-scoped (a system-level startup/license event), and empty string is
-- audit.Event's own Go zero-value posture for "not applicable" — same
-- reasoning as apt_upstreams' upstream_id decision in
-- 20260920111954_apt_upstreams, just applied one column earlier. No FK to
-- tenants/organizations for the same reason: this table must keep a
-- record even for an entity later deleted, and never cascade-delete an
-- audit trail.
--
-- Insert-only by application contract (audit.Store has no update/delete
-- method — see internal/audit/audit.go) — this migration adds no
-- trigger/permission enforcing that at the database level, matching the
-- Store interface being the sole enforcement mechanism in this pass.
--
-- No RBAC permission row here: this pass is durable persistence only —
-- no read/list/export API, so nothing to gate yet (see the product scope doc's
-- Phase 3 follow-up).
CREATE TABLE audit_events (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id       text NOT NULL DEFAULT '',
    organization_id text NOT NULL DEFAULT '',
    actor           text NOT NULL DEFAULT '',
    action          text NOT NULL DEFAULT '',
    artifact        text NOT NULL DEFAULT '',
    detail          text NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT now()
);

-- Shape a future ListForTenant follow-up will need: a tenant's records in
-- created_at order.
CREATE INDEX idx_audit_events_tenant_created ON audit_events (tenant_id, created_at);

-- Shape a future retention/export sweep will need: every record in
-- created_at order regardless of tenant.
CREATE INDEX idx_audit_events_created ON audit_events (created_at);
