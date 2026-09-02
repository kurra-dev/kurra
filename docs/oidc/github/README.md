# GitHub login

"Sign in with GitHub" is kurra's **OSS-baseline human login** —
compiled into every build (OSS and enterprise alike), off by default,
enabled with four environment variables and one GitHub OAuth App. It's
implemented in [`internal/githubauth`](../../../internal/githubauth);
see that package's doc comment for the code-level design.

A note on the name: this doc folder is `docs/oidc/github` because
that's how the feature is talked about day to day, but what's actually
implemented is GitHub's **classic OAuth2** authorization-code flow, not
OpenID Connect. GitHub has no `id_token`/discovery-document flow for a
human clicking a login button — that only exists for GitHub Actions'
workload-identity tokens (`token.actions.githubusercontent.com`), a
different audience entirely (a CI job authenticating to a cloud
provider). Here, the identity that a real OIDC `id_token` would carry
instead comes from a REST call to `api.github.com/user` after the OAuth2
token exchange. See [auth.md](auth.md) for the full mechanics.

**Enterprise** editions add arbitrary-IdP SAML/OIDC on top of this
(`enterprise/sso`) — Okta, Azure AD, Google Workspace, or any other
identity provider your organization already runs. GitHub login isn't
exclusive to OSS: an enterprise build still has it, enterprise just adds
more choices. If you need a non-GitHub IdP, or per-organization IdP
connections rather than one fixed deployment-wide login, that's what to
reach for instead.

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## What a login gets you

kurra has no session cookies and no web console. A successful GitHub
login mints and hands back an ordinary API token — the same
`auth.Token` the admin API issues, listable and revocable through
`DELETE /api/v1/tenants/{tenantID}/tokens/{tokenID}` like any other. See
[auth.md](auth.md) for why that's the deliberate terminal step of this
flow, not a simplified stand-in for a real UI.

## Setup

### 1. Migrate the database

GitHub login needs the `github_identities` table
(`internal/db/migrations/20260901110000_github_identities.tx.up.sql`).
`make db-migrate` (or the server's own startup migration) applies it —
nothing else to do here, it's part of kurra's core schema regardless of
whether you go on to configure the feature.

### 2. Pick the tenant new GitHub logins provision into

Every successful GitHub login is provisioned into one fixed tenant and
role, deployment-wide — there's no per-organization mapping the way
`enterprise/sso.Connection` has (see [data-model.md](data-model.md) for
why). Get the tenant ID you want to use — the `Default` tenant created
by kurra's first-run bootstrap works fine for a single-tenant
deployment; otherwise create one first via `POST
/api/v1/organizations/{orgID}/tenants`.

### 3. Register a GitHub OAuth App

In GitHub: **Settings → Developer settings → OAuth Apps → New OAuth
App** (an organization can register one under its own settings instead,
if you want the App owned by the org rather than a personal account).

| Field | Value |
|---|---|
| Homepage URL | Your kurra instance's public URL, e.g. `https://kurra.example.com` |
| Authorization callback URL | `<same base URL>/oauth/github/callback` — must match `KURRA_BASE_URL` below **exactly**, GitHub checks it verbatim |

Save it and note the **Client ID**, then generate and note a **Client
secret**.

### 4. Configure kurra

| Env var | Required | Meaning |
|---|---|---|
| `KURRA_BASE_URL` | yes | This instance's own externally-reachable base URL — baked into the callback URL sent to GitHub. Also used by enterprise SSO if that's configured; see [auth.md](auth.md). Left unset, kurra defaults to `http://localhost:8080` and logs a warning — fine for local dev, wrong for anything GitHub actually needs to redirect back to. |
| `KURRA_GITHUB_CLIENT_ID` | yes | From step 3. |
| `KURRA_GITHUB_CLIENT_SECRET` | yes | From step 3. Treat like any other credential — not logged, not echoed by any API. |
| `KURRA_GITHUB_DEFAULT_TENANT_ID` | yes | From step 2. Every GitHub login is provisioned here. |
| `KURRA_GITHUB_DEFAULT_ROLE` | no (default `member`) | One of `admin`, `security_manager`, `member`, `read_only` — see `tenancy.Role`. Applied to *every* successful login; there's no per-user override. An unrecognized value disables the feature entirely (logged at startup), rather than silently falling back to a default. |

All three of `KURRA_GITHUB_CLIENT_ID`/`_CLIENT_SECRET`/
`_DEFAULT_TENANT_ID` have to be set for the feature to turn on at all —
partial configuration just leaves it off, same as an unconfigured S3
bucket or AWS assumer role. Restart kurra; a successful startup logs
`"GitHub login enabled"` with the tenant/role it resolved. If nothing
logs, one of the three required vars is still empty.

For local dev, `make run` reads a gitignored `.env` file if one exists —
copy [`.env.example`](../../../.env.example) at the repo root to `.env`
and set the four vars there instead of exporting them by hand each time.

### 5. Try it

Open `<KURRA_BASE_URL>/oauth/github/login` in a browser. GitHub prompts
for its own login/consent if needed, then redirects back to kurra,
which mints a token and renders it once:

```
Signed in with GitHub. Your kurra API token (shown once — save it now):
cg_...
```

(A request that sends `Accept: application/json` — e.g. `curl -H
"Accept: application/json" -L '<base>/oauth/github/login'` — gets the
token as JSON instead. See [api.md](api.md).)

Use the token as a normal `Authorization: Bearer <token>` credential
against the admin API or any ecosystem route, exactly like a
manually-created token. Log in again with the same GitHub account and
you get a **new** token for the **same** provisioned user — nothing is
reused or cached beyond the identity mapping itself (see
[data-model.md](data-model.md)); revoke old tokens you no longer want
live the ordinary way.

## Troubleshooting

- **"invalid or missing oauth state"** — the `kurra_github_oauth_state`
  cookie wasn't sent back on the callback. Usually a client blocking
  third-party/short-lived cookies, or the callback landing on a
  different kurra instance (behind a load balancer with no sticky
  session) than the one that set the cookie — see
  [auth.md](auth.md)'s HA note.
- **GitHub shows "redirect_uri is not associated with this
  application"** — `KURRA_BASE_URL` doesn't exactly match what's
  registered as the OAuth App's callback URL (scheme, host, and
  trailing-slash-free path all have to match byte-for-byte).
- **Login succeeds but the token's role/tenant isn't what you
  expected** — `KURRA_GITHUB_DEFAULT_ROLE`/`_DEFAULT_TENANT_ID` are
  deployment-wide, not per-user; there's no way for an individual
  GitHub login to end up in a different tenant or a higher role than
  what's configured. If you need that, you need per-org SSO
  connections instead — see `enterprise/sso`.
