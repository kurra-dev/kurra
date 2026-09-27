SET statement_timeout = 0;

-- Makes audit_events' insert-only contract (see its own creating
-- migration's comment, and internal/audit.Store's doc: "this interface
-- has no update or delete method, and no implementation should add
-- one") a database-enforced guarantee, not just an application-layer
-- convention. A REVOKE would not do this: kurra connects as a single
-- role that also owns this table (it ran the CREATE TABLE), and
-- Postgres exempts a table's owner from its own object privileges — a
-- GRANT/REVOKE pair here would be silently ineffective. A trigger has no
-- such exemption: it fires for any UPDATE/DELETE regardless of who
-- issues it, and can only be bypassed by a session that first runs
-- ALTER TABLE ... DISABLE TRIGGER (a schema-modifying action, not
-- something a compromised or buggy application code path does in the
-- course of ordinary DML).
CREATE FUNCTION audit_events_reject_mutation() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'audit_events is insert-only: % is not permitted', TG_OP;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER audit_events_immutable
    BEFORE UPDATE OR DELETE ON audit_events
    FOR EACH ROW
    EXECUTE FUNCTION audit_events_reject_mutation();
