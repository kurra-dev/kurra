SET statement_timeout = 0;

-- GitHub OAuth2 login (see internal/githubauth) — kurra's OSS-baseline
-- human login, available in every build, OSS and enterprise alike. One
-- row per GitHub account (keyed by its stable numeric user id, not its
-- login — GitHub logins can be renamed) that has ever signed in,
-- mapping a returning login back to the tenancy.User provisioned for it
-- on first login. Same shape enterprise/sso's sso_identities table
-- uses, minus a connection_id: kurra has exactly one GitHub OAuth App
-- per deployment, not a per-organization set of IdP connections — see
-- githubauth.Config's doc.
CREATE TABLE github_identities (
    external_subject text PRIMARY KEY,
    tenancy_user_id   uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at        timestamptz NOT NULL DEFAULT now()
);
