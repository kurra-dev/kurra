SET statement_timeout = 0;

-- The user whose sign-in a session descends from, when that is not the
-- session's own user (a session derived across organizations). NULL means the
-- session is its own root. Deliberately no foreign key: a session derived into
-- another organization is authorised by that organization's own membership
-- and need not die with the root user row.
ALTER TABLE sessions ADD COLUMN root_user_id uuid;

CREATE INDEX sessions_root_user_id_idx ON sessions (root_user_id) WHERE root_user_id IS NOT NULL;

-- Live sessions derived before the column existed: link each to the fresh
-- sign-in it was copied from (same auth_time, same email, another
-- organization). Best effort; it only ever adds a fence.
UPDATE sessions d
SET root_user_id = m.root_user_id
FROM (
    SELECT DISTINCT ON (d2.id) d2.id, p.user_id AS root_user_id
    FROM sessions d2
    JOIN users du ON du.id = d2.user_id
    JOIN sessions p
      ON p.auth_time = d2.auth_time
     AND p.user_id <> d2.user_id
     AND p.auth_time >= p.created_at - interval '2 seconds'
    JOIN users pu
      ON pu.id = p.user_id
     AND pu.organization_id <> du.organization_id
     AND lower(pu.email) = lower(du.email)
    WHERE d2.revoked_at IS NULL
      AND d2.expires_at > now()
      AND d2.auth_time < d2.created_at - interval '1 second'
    ORDER BY d2.id, p.created_at
) m
WHERE d.id = m.id;
