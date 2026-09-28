SET statement_timeout = 0;

DROP INDEX idx_audit_events_org_seq;
DROP INDEX idx_audit_events_tenant_seq;
DROP INDEX idx_audit_events_seq;

ALTER TABLE audit_events
    DROP COLUMN hash,
    DROP COLUMN prev_hash,
    DROP COLUMN seq;
