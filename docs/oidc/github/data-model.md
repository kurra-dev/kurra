# GitHub login — data model

**One table, `github_identities`**
([migration](../../../internal/db/migrations/20260901110000_github_identities.tx.up.sql)),
plus the generic tables every login flow in kurra shares
(`users`, `memberships`, `api_tokens` — `internal/db`'s core schema).
No GitHub-specific config table: unlike `enterprise/sso`'s
`sso_connections`, there's exactly one GitHub OAuth App per deployment,
configured entirely through environment variables
(`KURRA_GITHUB_CLIENT_ID`/`_CLIENT_SECRET`/`_DEFAULT_TENANT_ID`/
`_DEFAULT_ROLE` — see [README.md](README.md)), so there's nothing
per-organization to persist.

```sql
CREATE TABLE github_identities (
    external_subject text PRIMARY KEY,
    tenancy_user_id   uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at        timestamptz NOT NULL DEFAULT now()
);
```

| Column | Meaning |
|---|---|
| `external_subject` | GitHub's numeric account ID, as a decimal string — never the `login`/username, which can be renamed. Primary key: one row per GitHub account that has ever logged in, deployment-wide (not scoped to a connection, since there's only one). |
| `tenancy_user_id` | The `users.id` row provisioned for this account on first login. `ON DELETE CASCADE`: deleting the `tenancy.User` (e.g. via an admin API user-removal path, if/when one exists) also drops the identity mapping — a subsequent login from the same GitHub account is treated as brand new, provisioning a fresh user rather than erroring against a dangling reference. |
| `created_at` | When this GitHub account first logged in — not updated on subsequent logins. |

## Compared to `enterprise/sso`'s `sso_identities`

Same shape, minus a `connection_id` — this table's rows aren't scoped to
a per-organization connection, because there is no per-organization
connection to scope them to:

| | `github_identities` (this feature) | `sso_identities` (`enterprise/sso`) |
|---|---|---|
| Primary key | `external_subject` alone | `(connection_id, external_subject)` |
| One row means | "this GitHub account has logged in, ever" | "this IdP subject has logged in, through this specific connection" |
| Config source | 4 env vars, one fixed deployment-wide `Config` | `sso_connections` table, one row per organization/IdP |
| Provisioning target | always `KURRA_GITHUB_DEFAULT_TENANT_ID`/`_DEFAULT_ROLE` | `Connection.DefaultTenantID`/`DefaultRole`, per connection |

An operator who needs the same GitHub account provisioned differently
per organization — or a non-GitHub IdP entirely — needs
`enterprise/sso`'s per-connection model instead; this table's
single-global-connection shape can't express that.

## What's deliberately *not* stored

- **No access/refresh token.** The GitHub OAuth access token obtained
  during the exchange (`exchangeCode`) is used exactly once, in-memory,
  to call the GitHub API, then discarded — never persisted, never
  reusable to call the GitHub API again later on the account's behalf.
  kurra only ever needs the identity it reveals at login time, not
  ongoing access to GitHub itself.
- **No email column.** `email` is read from the GitHub API at login
  time and written straight into `users.email` (a generic column every
  provisioning path — admin API or any login flow — shares), not
  duplicated onto `github_identities`. A later change to the GitHub
  account's email has no effect on the already-provisioned kurra user
  unless re-provisioned by hand through the admin API.
- **No GitHub login/username, avatar, org membership, or any other
  profile field.** Scope is `read:user user:email` — enough to resolve
  a stable identity and a best-effort email, nothing this flow uses any
  richer profile data for.
