SET statement_timeout = 0;

-- Profile snapshot from GitHub's GET /user, refreshed on every login (see
-- internal/githubauth.Handler.provision) — not just captured at
-- first-login provisioning, since a GitHub login/display name/avatar can
-- all change over time. external_subject (the numeric id) stays the
-- immutable key; these columns are just the human-readable form of it.
ALTER TABLE github_identities
    ADD COLUMN external_login text NOT NULL DEFAULT '',
    ADD COLUMN name            text NOT NULL DEFAULT '',
    ADD COLUMN avatar_url      text NOT NULL DEFAULT '';
