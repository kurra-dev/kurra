# GitHub login — data model

**Two tables**, `github_identities`
([migration](../../../internal/db/migrations/20260901110000_github_identities.tx.up.sql),
[profile columns](../../../internal/db/migrations/20260902100000_github_identity_profile.tx.up.sql))
and `sessions`
([migration](../../../internal/db/migrations/20260901120000_sessions.tx.up.sql),
shared with every other login flow's browser sessions, not GitHub-specific),
plus the generic tables every login flow in kurra shares (`users`,
`memberships`, `api_tokens` — `internal/db`'s core schema). No
GitHub-specific config table: unlike `enterprise/sso`'s
`sso_connections`, there's exactly one GitHub OAuth App per deployment,
configured entirely through environment variables
(`KURRA_GITHUB_CLIENT_ID`/`_CLIENT_SECRET`/`_DEFAULT_TENANT_ID`/
`_DEFAULT_ROLE`/`_ALLOW_SIGNUP` — see [README.md](README.md)), so
there's nothing per-organization to persist.

## `github_identities`

```sql
CREATE TABLE github_identities (
    external_subject text PRIMARY KEY,
    tenancy_user_id   uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at        timestamptz NOT NULL DEFAULT now(),
    external_login    text NOT NULL DEFAULT '',
    name              text NOT NULL DEFAULT '',
    avatar_url        text NOT NULL DEFAULT ''
);
```

| Column | Meaning |
|---|---|
| `external_subject` | GitHub's numeric account ID, as a decimal string — never the `login`/username, which can be renamed. Primary key: one row per GitHub account that has ever logged in, deployment-wide (not scoped to a connection, since there's only one). |
| `tenancy_user_id` | The `users.id` row provisioned for this account on first login. `ON DELETE CASCADE`: deleting the `tenancy.User` (e.g. via an admin API user-removal path, if/when one exists) also drops the identity mapping — a subsequent login from the same GitHub account is treated as brand new, provisioning a fresh user rather than erroring against a dangling reference. |
| `created_at` | When this GitHub account first logged in — not updated on subsequent logins. |
| `external_login` / `name` / `avatar_url` | A display-profile snapshot from `GET /user`, added by a later migration. Refreshed on **every** login (`UpdateProfile`, best-effort — a failure here is logged and never fails the login), unlike `created_at`, since a GitHub display name or avatar can change over time while the account's numeric identity can't. |

## `sessions`

Shared by every login flow that ends in a browser session — GitHub
login today, an enterprise SSO callback tomorrow — not created or
queried by anything in `internal/githubauth` beyond calling
`session.Store.Create`:

```sql
CREATE TABLE sessions (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    tenant_id       uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    session_hash    bytea NOT NULL UNIQUE,
    user_agent      text NOT NULL DEFAULT '',
    ip              text NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT now(),
    last_seen_at    timestamptz NOT NULL DEFAULT now(),
    expires_at      timestamptz NOT NULL,
    idle_timeout_ms bigint NOT NULL,
    revoked_at      timestamptz
);
CREATE INDEX idx_sessions_user ON sessions(user_id);
```

`session_hash` is an unsalted SHA-256 hash of the cookie's plaintext
value — the same rationale as `api_tokens.token_hash`: appropriate for
a high-entropy random value, not a password. The plaintext is never
stored, only handed to the browser once at creation. `idle_timeout_ms`
is captured per-row at creation time (resolved from the owning
organization's settings then, not re-read on every request) so an
org-level override can apply to a session without every `Verify` call
needing to look anything else up; stored in milliseconds rather than
seconds so a sub-second override value can't silently round down to
"expire immediately" the way whole-second truncation would.
`revoked_at` makes revocation (logout, force-logout, an idle/absolute
timeout) instant and explicit rather than relying only on
`expires_at`.

## What's *not* stored in either table

- **No GitHub OAuth access/refresh token.** The token obtained during
  the exchange (`exchangeCode`) is used exactly once, in-memory, to
  call the GitHub API, then discarded — never persisted, never reusable
  to call the GitHub API again later on the account's behalf. kurra
  only ever needs the identity it reveals at login time, not ongoing
  access to GitHub itself.
- **No plaintext session id.** Only `session_hash` — see above.
- **No onboarding/select-organization token state.** Despite
  authorizing a real action (creating an organization, choosing which
  one to sign into), `OnboardingToken`/`SelectOrganizationToken` are
  never written to any table — they're HMAC-signed, expiring, opaque
  bearer strings the token itself carries every field needed to
  redeem it, with single-use enforcement done by an in-process,
  in-memory nonce map instead of a database row. See
  [auth.md](auth.md#ha-note) for the HA implication of that choice.

## Compared to `enterprise/sso`'s `sso_identities`

Same core shape, minus a `connection_id` — this table's rows aren't
scoped to a per-organization connection, because there is no
per-organization connection to scope them to:

| | `github_identities` (this feature) | `sso_identities` (`enterprise/sso`) |
|---|---|---|
| Primary key | `external_subject` alone | `(connection_id, external_subject)` |
| One row means | "this GitHub account has logged in, ever" | "this IdP subject has logged in, through this specific connection" |
| Config source | env vars, one fixed deployment-wide `Config` | `sso_connections` table, one row per organization/IdP |
| Provisioning target | invite, else `DefaultTenantID`/`DefaultRole`, else a self-signup-created org (see [auth.md](auth.md)) | `Connection.DefaultTenantID`/`DefaultRole`, per connection |

An operator who needs the same GitHub account provisioned differently
per organization — or a non-GitHub IdP entirely — needs
`enterprise/sso`'s per-connection model instead; this table's
single-global-connection shape can't express that.
