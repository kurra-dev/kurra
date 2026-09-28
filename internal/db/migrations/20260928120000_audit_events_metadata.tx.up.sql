SET statement_timeout = 0;

-- Structured, machine-queryable context for an audit_events row —
-- internal/audit.Event.Metadata's durable counterpart. Detail stays the
-- free-text human-readable one-liner every existing row already has;
-- metadata is additive and starts empty for all of them ('{}' is exactly
-- their correct historical value, since nothing was ever captured before
-- this column existed — no backfill needed).
--
-- This is deliberately the only schema change most future audit-event
-- attributes should ever need (actor IP/user-agent, role-from/role-to on a
-- privileged change, an export's row-count/digest, ...): a new key in this
-- column, not a new ALTER TABLE. Same jsonb-settings-column convention as
-- organizations.settings/tenants.settings (20260828081546_organizations).
ALTER TABLE audit_events ADD COLUMN metadata jsonb NOT NULL DEFAULT '{}';
