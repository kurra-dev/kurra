SET statement_timeout = 0;

-- Tamper-evidence via hash chaining (PCI-DSS 10.5.5's "change-detection
-- ... on log data") on top of audit_events' existing DB-enforced
-- insert-only trigger — see internal/audit/postgres.Store.Record's own
-- doc for the write-path protocol and internal/audit/postgres.Store.
-- VerifyChain/cmd/auditverify for how a chain is checked independently
-- later.
--
-- seq is the definitive per-row ordering this feature hangs off of —
-- deliberately NOT created_at (clock ties are possible) and NOT id (a
-- uuid has no ordering at all). Existing rows backfill with whatever
-- order Postgres assigns them (unspecified, since nothing before this
-- migration recorded write order) -- harmless: those rows are never
-- hash-chained (see prev_hash/hash's own default below), only rows
-- recorded from this migration onward are.
--
-- prev_hash/hash default to '' for exactly that reason: every existing
-- row predates chaining and stays that way permanently, a documented
-- cutover point rather than a retrofitted, false sense of provenance
-- for data this feature never actually covered.
ALTER TABLE audit_events
    ADD COLUMN seq bigserial,
    ADD COLUMN prev_hash text NOT NULL DEFAULT '',
    ADD COLUMN hash text NOT NULL DEFAULT '';

CREATE UNIQUE INDEX idx_audit_events_seq ON audit_events (seq);

-- Shape Store.Record's per-insert "find the current chain head" lookup
-- and VerifyChain's ordered walk both need, one per chain type — tenant-
-- scoped chains, and organization-scoped chains (which also cover the
-- system chain: tenant_id = '' AND organization_id = '' is a valid,
-- literal chain key of its own, not a special case at the SQL level).
CREATE INDEX idx_audit_events_tenant_seq ON audit_events (tenant_id, seq DESC);
CREATE INDEX idx_audit_events_org_seq ON audit_events (organization_id, seq DESC) WHERE tenant_id = '';
