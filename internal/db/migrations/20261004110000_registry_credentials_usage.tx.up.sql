SET statement_timeout = 0;

-- When the secret was last set, and when a real upstream fetch last applied
-- the credential. Existing rows backfill secret_rotated_at from created_at:
-- updated_at also moves on a rename, so it could overstate how recently the
-- secret changed, while created_at can only understate it (a rotation
-- reported as older than it is errs on the side of prompting one).
-- last_used_at stays NULL until the first use.
ALTER TABLE registry_credentials
    ADD COLUMN secret_rotated_at timestamptz,
    ADD COLUMN last_used_at timestamptz;

UPDATE registry_credentials SET secret_rotated_at = created_at;

ALTER TABLE registry_credentials
    ALTER COLUMN secret_rotated_at SET NOT NULL,
    ALTER COLUMN secret_rotated_at SET DEFAULT now();
