# GitHub login

"Sign in with GitHub" is kurra's **OSS-baseline human login** —
compiled into every build (OSS and enterprise alike), off by default,
enabled with a GitHub OAuth App and a handful of environment variables.
It's implemented in [`internal/githubauth`](../../../internal/githubauth)
(plus [`internal/api/github_onboarding.go`](../../../internal/api/github_onboarding.go)
for the two screens it can redirect to); see that package's doc comment
for the code-level design.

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

A successful GitHub login signs the browser into kurra's web console:
it creates a server-side session, sets its cookie
(`kurra_session`), and redirects into `/dashboard/`. There's no token
shown on screen — minting a long-lived `cg_...` API token (the same
`auth.Token` the admin API issues) is a separate, in-app action from the
console's Tokens screen once signed in, not something login itself
does. See [auth.md](auth.md) for why that split exists and
[api.md](api.md) for the exact response shape.

## Two ways to configure it

Every deployment picks one of two provisioning modes for a **brand-new**
GitHub account (one with no existing kurra identity yet) — a returning
account always signs back into whatever it already belongs to,
regardless of which mode is configured:

- **Fixed tenant** (`KURRA_GITHUB_DEFAULT_TENANT_ID`) — every new GitHub
  login joins one pre-existing tenant, at `KURRA_GITHUB_DEFAULT_ROLE`.
  Right for a self-hosted, single-organization deployment: everyone who
  authenticates is a member of the one tenant that already exists.
- **Self-signup** (`KURRA_GITHUB_ALLOW_SIGNUP=true`, leave
  `_DEFAULT_TENANT_ID` unset) — a brand-new GitHub account is sent to
  the web console's "Create your organization" screen instead, and
  creates its own Organization + Tenant, becoming its Admin. Right for a
  SaaS deployment where anyone can sign up and gets their own isolated
  org. See [flows.md](flows.md) for the sequence and
  [auth.md](auth.md)'s "Provisioning" section for the precedence rule
  when both are set (the fixed tenant always wins).

A returning identity whose account has since picked up membership in
**more than one** organization (via an invite elsewhere, or by creating
an additional org from the switcher) is sent to an
"Choose an organization" screen instead of guessing — see
[flows.md](flows.md).

## Setup

### 1. Migrate the database

GitHub login needs the `github_identities` and `sessions` tables
(`internal/db/migrations/20260901110000_github_identities.tx.up.sql`,
`20260902100000_github_identity_profile.tx.up.sql`,
`20260901120000_sessions.tx.up.sql`). `make db-migrate` (or the server's
own startup migration) applies them — nothing else to do here, they're
part of kurra's core schema regardless of whether you go on to configure
the feature.

### 2. Pick a provisioning mode

See "Two ways to configure it" above — decide fixed-tenant or
self-signup before continuing, since it changes which env var you set
in step 4. For a fixed-tenant deployment, get the tenant ID you want to
use now — the `Default` tenant created by kurra's first-run bootstrap
works fine for a single-tenant deployment; otherwise create one first
via `POST /api/v1/organizations/{orgID}/tenants`.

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
| `KURRA_GITHUB_DEFAULT_TENANT_ID` | one of this or `_ALLOW_SIGNUP` | Fixed-tenant mode: from step 2. Left unset in a single-tenant OSS deployment, it auto-resolves to the one seeded tenant — see `cmd/kurra/github_auth.go`'s `resolveDefaultTenant`. Set explicitly, it must reference a tenant that actually exists — a stale value (e.g. after a dev-DB reset) disables the whole feature at startup rather than failing per-login; see Troubleshooting. |
| `KURRA_GITHUB_ALLOW_SIGNUP` | one of this or `_DEFAULT_TENANT_ID` | Self-signup mode: `true` sends a brand-new GitHub account to the onboarding screen to create its own org/tenant instead. Ignored if `_DEFAULT_TENANT_ID` is also set (explicitly or auto-resolved) — a pure self-signup deployment must leave `_DEFAULT_TENANT_ID` unset. |
| `KURRA_GITHUB_DEFAULT_ROLE` | no (default `member`) | One of `admin`, `security_manager`, `member`, `read_only` — see `tenancy.Role`. Only applied on the fixed-tenant path; self-signup always makes the creator `admin` of their own new org, regardless of this value. An unrecognized value disables the feature entirely (logged at startup), rather than silently falling back to a default. |

`KURRA_GITHUB_CLIENT_ID`/`_CLIENT_SECRET` plus one of
`_DEFAULT_TENANT_ID`/`_ALLOW_SIGNUP` have to be set for the feature to
turn on at all — partial configuration just leaves it off, same as an
unconfigured S3 bucket or AWS assumer role. Restart kurra; a successful
startup logs `"GitHub login enabled"` with `default_tenant_id`,
`default_role`, and `allow_signup` — in self-signup mode
`default_tenant_id` logs empty and `default_role` is present but
unused (see the table above). If nothing logs, one of the required
vars is still empty or invalid.

For local dev, `make run` reads a gitignored `.env` file if one exists —
copy [`.env.example`](../../../.env.example) at the repo root to `.env`
and set the vars there instead of exporting them by hand each time.

The web console also needs `KURRA_WEB_UI_ENABLED=true` (serving the SPA
at `/dashboard/*` from the Go binary itself) for a browser to land
anywhere after signing in — see Troubleshooting if it's off.

### 5. Try it

Open `<KURRA_BASE_URL>/oauth/github/login` in a browser. GitHub prompts
for its own login/consent if needed, then redirects back to kurra,
which signs the browser in and lands on:

- **Fixed-tenant mode, or a returning identity**: straight into
  `/dashboard/` (or wherever `?next=` pointed, if this login was
  reached via a `next` bounce — see [auth.md](auth.md)).
- **Self-signup, brand-new identity**: `/dashboard/onboarding`, to name
  the new organization and its first tenant, then into `/dashboard/`.
- **Returning identity with more than one organization**:
  `/dashboard/select-organization`, to pick which one to sign into.

See [flows.md](flows.md) for the full sequence of each, and
[api.md](api.md) for the underlying endpoints the console calls.

## Troubleshooting

- **`/oauth/github/login` is a 404** — the whole feature failed to wire
  up at startup; the routes simply aren't registered (see
  [api.md](api.md)). Check the startup log for one of: `KURRA_GITHUB_*`
  unset, `KURRA_GITHUB_DEFAULT_ROLE` unrecognized, or (fixed-tenant mode
  only) `KURRA_GITHUB_DEFAULT_TENANT_ID` not referencing an existing
  tenant — the last one is easy to hit after a dev-DB reset, since
  kurra's bootstrap mints a fresh random tenant UUID every time, and a
  `.env` pinned to the old one goes stale silently until the next
  restart.
- **Signed in, but the browser lands on a 404 instead of the console** —
  `KURRA_WEB_UI_ENABLED` is off (or unset), so `/dashboard/*` isn't
  registered at all. The session cookie is still valid at this point;
  it's only the SPA fallback that's missing.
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
- **Onboarding/select-organization link says "invalid or expired
  token"** — these links are single-use and expire after 15 minutes
  (`onboardingTokenTTL`); reloading the tab, going back, or waiting too
  long to submit the form all produce this. Log in again to mint a
  fresh one.
- **Login succeeds but the account's role/tenant isn't what you
  expected** — on the fixed-tenant path, `KURRA_GITHUB_DEFAULT_ROLE`/
  `_DEFAULT_TENANT_ID` are deployment-wide, not per-user; there's no way
  for an individual GitHub login to land in a different tenant or a
  higher role than what's configured. On the self-signup path, the
  creator of a new organization is always made `admin` of it, and
  nothing else. If you need per-account variation, you need per-org SSO
  connections instead — see `enterprise/sso`.
