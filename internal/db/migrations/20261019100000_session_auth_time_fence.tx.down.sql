SET statement_timeout = 0;

DROP TABLE session_revocations;

ALTER TABLE sessions
    DROP COLUMN auth_time;
