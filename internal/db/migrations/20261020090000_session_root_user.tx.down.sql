SET statement_timeout = 0;

DROP INDEX sessions_root_user_id_idx;

ALTER TABLE sessions DROP COLUMN root_user_id;
