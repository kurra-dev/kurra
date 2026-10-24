SET statement_timeout = 0;

-- created_by must accept NULL: a token with no attributed user (e.g. the
-- bootstrap admin token, see internal/auth/auth.go's doc on
-- Principal.UserID) has nothing non-empty to insert here. Matches
-- api_tokens.created_by's nullability (internal/db/migrations
-- /20260827120000_core.tx.up.sql).
ALTER TABLE private_network_allowlist_entries ALTER COLUMN created_by DROP NOT NULL;
