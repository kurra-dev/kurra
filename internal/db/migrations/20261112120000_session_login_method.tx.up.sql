SET statement_timeout = 0;

-- The login type (auth.mode) a session was signed in under. A self-hosted
-- server refuses a session of any other login type, so switching the type
-- ends every older session without a sweep that could stop part-way. Empty
-- where the server runs several login types at once (SaaS). Sessions from
-- before this column carry none, so a self-hosted server signs everyone in
-- once more.
ALTER TABLE sessions ADD COLUMN login_method text NOT NULL DEFAULT '';
