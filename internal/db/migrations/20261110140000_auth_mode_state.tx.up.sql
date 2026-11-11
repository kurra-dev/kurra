SET statement_timeout = 0;

-- The login type (auth.mode) a self-hosted organization last started with.
-- A start under another mode ends every browser session, so a session from
-- the old login type does not outlive the switch.
CREATE TABLE auth_mode_state (
    organization_id uuid PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
    mode            text NOT NULL,
    changed_at      timestamptz NOT NULL DEFAULT now()
);
