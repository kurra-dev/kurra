# GitHub login

"Sign in with GitHub" is kurra's **OSS-baseline human login**:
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
human clicking a login button: that only exists for GitHub Actions'
workload-identity tokens (`token.actions.githubusercontent.com`), a
different audience entirely (a CI job authenticating to a cloud
provider). Here, the identity that a real OIDC `id_token` would carry
instead comes from a REST call to `api.github.com/user` after the OAuth2
token exchange. See [auth.md](auth.md) for the full mechanics.

**Enterprise** editions add arbitrary-IdP SAML/OIDC on top of this
(`enterprise/sso`): Okta, Azure AD, Google Workspace, or any other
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
shown on screen: minting a long-lived `kurra_...` API token (the same
`auth.Token` the admin API issues) is a separate, in-app action from the
console's Tokens screen once signed in, not something login itself
does. See [auth.md](auth.md) for why that split exists and
[api.md](api.md) for the exact response shape.

## Who can join

A GitHub account can be created by anyone, so having one is never enough
to join a tenant. What happens to a **brand-new** GitHub account (one
with no existing kurra identity yet) is decided by these, in order; a
returning account always signs back into whatever it already belongs to,
regardless of which are configured:

- **First owner** (every edition but SaaS, nothing to configure): while
  the organization has no owner, the first account to sign in becomes its
  owner and an admin of the default tenant. Sign in yourself before the
  deployment is reachable by anyone else. See [auth.md](auth.md).
- **Allowlist** (`KURRA_GITHUB_JOIN_ORGS`, `_JOIN_EMAIL_DOMAINS`,
  `_JOIN_USERS`): an account matching any entry joins the default tenant
  (`KURRA_GITHUB_DEFAULT_TENANT_ID`, or the one seeded tenant of a
  single-tenant deployment) at `KURRA_GITHUB_DEFAULT_ROLE` with no invite.
  Right for "everyone in our GitHub organization or at our company
  domain".
- **Invite** (the default, nothing to configure): an administrator
  invites a GitHub login; the invite is bound to that account's numeric
  id, so a re-registered login cannot take it. The invitee signs in, sees
  the invitation on the onboarding screen and accepts it. This is the
  whole story for a deployment with only a client id and secret
  configured: it is **invite-only**.
- **Open** (`KURRA_GITHUB_JOIN_ANY=true`): every GitHub account with a
  verified email joins the default tenant. Only with
  `KURRA_GITHUB_DEFAULT_ROLE=reader`; kurra logs a warning at every
  start. For a public demo, or to knowingly keep the pre-allowlist
  behavior. Cannot be combined with the three lists.
- **Self-signup** (`KURRA_GITHUB_ALLOW_SIGNUP=true`): an account that
  nothing above admits and that holds no invite is sent to the web
  console's "Create your organization" screen instead, and creates its
  own Organization + Tenant, becoming its Admin. SaaS only, where anyone
  can sign up and gets their own isolated org: every other edition runs
  exactly one organization, so it ignores the setting (with a warning at
  start) and stays invite-only for these accounts. It never lets an
  account into the default tenant. See [flows.md](flows.md) and
  [auth.md](auth.md)'s "Provisioning" section for the order.

With none of these, an unknown account is refused (403 "no account
exists for this GitHub login") and the refusal is recorded as an
`auth.failure` audit event naming the login and GitHub id.

Allowlists are checked at sign-in only. Removing someone from the GitHub
organization or the email domain later does not remove their kurra
membership, and removing a member in kurra is not permanent while they
still match the allowlist: the next sign-in re-admits them. To evict
someone for good, remove them from the allowlist source, or move to
invite-only.

A returning identity whose account has since picked up membership in
**more than one** organization (via an invite elsewhere, or by creating
an additional org from the switcher) is sent to an
"Choose an organization" screen instead of guessing. See
[flows.md](flows.md).

## Setup

### 1. Migrate the database

GitHub login needs the `github_identities` and `sessions` tables
(`internal/db/migrations/20260901110000_github_identities.tx.up.sql`,
`20260902100000_github_identity_profile.tx.up.sql`,
`20260901120000_sessions.tx.up.sql`). `make db-migrate` (or the server's
own startup migration) applies them: nothing else to do here, they're
part of kurra's core schema regardless of whether you go on to configure
the feature.

### 2. Decide who can join

See "Who can join" above: decide between invite-only, an allowlist and
self-signup before continuing, since it changes which env vars you set in
step 4. For an allowlist, the tenant people join is the `Default` tenant
created by kurra's first-run bootstrap in a single-tenant deployment;
otherwise create one first via
`POST /api/v1/organizations/{orgID}/tenants` and use its ID as
`KURRA_GITHUB_DEFAULT_TENANT_ID`.

Prefer numeric ids over names in `_JOIN_USERS` and `_JOIN_ORGS`: GitHub
lets anyone claim a login or organization name once it is released, but
an id never changes. Look one up with
`curl https://api.github.com/users/<login>` or
`curl https://api.github.com/orgs/<org>` and use the `id` field as
`id:<number>`. kurra warns at startup about every entry given by name.

### 3. Register a GitHub OAuth App

In GitHub: **Settings → Developer settings → OAuth Apps → New OAuth
App** (an organization can register one under its own settings instead,
if you want the App owned by the org rather than a personal account).

| Field | Value |
|---|---|
| Homepage URL | Your kurra instance's public URL, e.g. `https://kurra.example.com` |
| Authorization callback URL | `<same base URL>/oauth/github/callback`: must match `KURRA_BASE_URL` below **exactly**, GitHub checks it verbatim |

Save it and note the **Client ID**, then generate and note a **Client
secret**.

### 4. Configure kurra

| Env var | Required | Meaning |
|---|---|---|
| `KURRA_BASE_URL` | yes | This instance's own externally-reachable base URL: baked into the callback URL sent to GitHub. Also used by enterprise SSO if that's configured; see [auth.md](auth.md). Left unset, kurra defaults to `http://localhost:8080` and logs a warning; fine for local dev, wrong for anything GitHub actually needs to redirect back to. It must also be `https://` (or `localhost`): the session cookie is always `Secure`, so over plain `http://` the browser drops it and sign-in loops back to the sign-in page (kurra warns at start). |
| `KURRA_GITHUB_CLIENT_ID` | yes | From step 3. |
| `KURRA_GITHUB_CLIENT_SECRET` | yes | From step 3. Treat like any other credential: not logged, not echoed by any API. |
| `KURRA_GITHUB_JOIN_ORGS` | no | Comma-separated GitHub organizations whose members join without an invite: a login (`acme`) or `id:<number>`. Only an **active** `admin` or `member` counts; a pending invitation or a billing manager does not. Needs the `read:org` OAuth scope, which kurra requests **only** when this is set, and the OAuth App must be approved by organizations that restrict third-party apps or require SAML SSO (otherwise their members are refused and kurra logs why). |
| `KURRA_GITHUB_JOIN_EMAIL_DOMAINS` | no | Comma-separated bare domains (`acme.com`) whose **verified** GitHub emails join without an invite. Matching is exact on the part after the last `@`: `evil.acme.com` and `notacme.com` do not match `acme.com`. Use only domains whose every mailbox you control; public mail providers and GitHub's own no-reply domains are refused at startup. A verified address proves control of the mailbox when it was verified, not that the person still works for you. |
| `KURRA_GITHUB_JOIN_USERS` | no | Comma-separated GitHub accounts that join without an invite: a login (`octocat`, case-insensitive) or `id:<number>`. |
| `KURRA_GITHUB_JOIN_ANY` | no | `true` admits every GitHub account with a verified email (see "Who can join"). Needs `_DEFAULT_ROLE=reader`, excludes the three lists above, must be exactly `true` or `false`. |
| `KURRA_GITHUB_DEFAULT_TENANT_ID` | no | The tenant the allowlist and `_JOIN_ANY` admit into. Left unset, it resolves to the one seeded tenant of a single-tenant OSS deployment, but only when a `_JOIN_*` rule is set (see `internal/app/github_auth.go`'s `resolveDefaultTenant`); with several tenants it must be set. Setting it admits nobody by itself. It must reference a tenant that actually exists: a stale value (e.g. after a dev-DB reset) disables the whole feature at startup rather than failing per-login; see Troubleshooting. |
| `KURRA_GITHUB_ALLOW_SIGNUP` | no | SaaS only; ignored, with a warning, by every other edition, which runs exactly one organization. `true` sends a brand-new GitHub account that no rule admits, and that holds no invite, to the onboarding screen to create its own org/tenant. Independent of `_DEFAULT_TENANT_ID`: accounts an allowlist admits still join that tenant. |
| `KURRA_GITHUB_DEFAULT_ROLE` | no (default `reader`) | One of `admin`, `security_manager`, `publisher`, `reader`: see `tenancy.Role`. Applied to accounts an allowlist or `_JOIN_ANY` admits; self-signup always makes the creator `admin` of their own new org, and an invite carries its own role. An unrecognized value disables the feature entirely (logged at startup), rather than silently falling back to a default. |

Malformed `_JOIN_*` entries (a bad login or `id:`, a domain that is not a
bare DNS name) stop kurra at startup with a message naming the setting
and the entry.

Only `KURRA_GITHUB_CLIENT_ID`/`_CLIENT_SECRET` have to be set for the
feature to turn on: with nothing else it is invite-only. Partial
configuration (one of the two) leaves it off, same as an unconfigured S3
bucket or AWS assumer role. Restart kurra; a successful startup logs
`"GitHub login enabled"` with `default_tenant_id`, `default_role`, and
`allow_signup`, and a warning stating the join posture (invite-only, or
open to every account). If nothing logs, one of the required vars is
still empty or invalid.

For local dev, `make run` reads a gitignored `.env` file if one exists:
copy [`.env.example`](../../../.env.example) at the repo root to `.env`
and set the vars there instead of exporting them by hand each time.

The web console is always served at `/dashboard/*` from the Go binary
itself, so a browser has somewhere to land after signing in.

### 5. Try it

Open `<KURRA_BASE_URL>/oauth/github/login` in a browser. GitHub prompts
for its own login/consent if needed, then redirects back to kurra,
which signs the browser in and lands on:

- **An account an allowlist admits, or a returning identity**: straight
  into `/dashboard/` (or wherever `?next=` pointed, if this login was
  reached via a `next` bounce; see [auth.md](auth.md)).
- **A brand-new identity with an invite, or with self-signup enabled**:
  `/dashboard/onboarding`, to accept the invite and/or name a new
  organization and its first tenant (the create form only appears when
  self-signup is enabled), then into `/dashboard/`.
- **A brand-new identity nothing admits, no invite, no self-signup**: a
  403 page.
- **Returning identity with more than one organization**:
  `/dashboard/select-organization`, to pick which one to sign into.

See [flows.md](flows.md) for the full sequence of each, and
[api.md](api.md) for the underlying endpoints the console calls.

## Troubleshooting

- **`/oauth/github/login` is a 404**: the whole feature failed to wire
  up at startup; the routes simply aren't registered (see
  [api.md](api.md)). Check the startup log for one of: `KURRA_GITHUB_*`
  unset, `KURRA_GITHUB_DEFAULT_ROLE` unrecognized, or an explicit
  `KURRA_GITHUB_DEFAULT_TENANT_ID` not referencing an existing
  tenant: the last one is easy to hit after a dev-DB reset, since
  kurra's bootstrap mints a fresh random tenant UUID every time, and a
  `.env` pinned to the old one goes stale silently until the next
  restart.
- **A member of several organizations lands on a "not found" page after
  signing in**: the console has no select-organization page yet, so
  `/dashboard/select-organization` shows its not-found page. No session
  exists at that point; only the signed `token` in the address.
- **"invalid or missing oauth state"**: the `kurra_github_oauth_state`
  cookie wasn't sent back on the callback. Usually a client blocking
  third-party/short-lived cookies, or the callback landing on a
  different kurra instance (behind a load balancer with no sticky
  session) than the one that set the cookie. See
  [auth.md](auth.md)'s HA note.
- **GitHub shows "redirect_uri is not associated with this
  application"**: `KURRA_BASE_URL` doesn't exactly match what's
  registered as the OAuth App's callback URL (scheme, host, and
  trailing-slash-free path all have to match byte-for-byte).
- **Onboarding/select-organization link says "invalid or expired
  token"**: these links are single-use and expire after 15 minutes
  (`onboardingTokenTTL`); reloading the tab, going back, or waiting too
  long to submit the form all produce this. Log in again to mint a
  fresh one.
- **A new person gets a 403 "no account exists for this GitHub
  login"**: no join rule matched and they hold no invite. Invite their
  GitHub login, or add them to an allowlist. The `auth.failure` audit
  event names the login and GitHub id. If you expected an
  organization or email-domain match, check the startup log and the
  sign-in log for "organization memberships are not readable" (the
  OAuth App is not approved by the organization, or lacks `read:org`),
  and that the person's address at the domain is **verified** on GitHub.
- **Login succeeds but the account's role/tenant isn't what you
  expected**: for accounts an allowlist admits, `KURRA_GITHUB_DEFAULT_ROLE`/
  `_DEFAULT_TENANT_ID` are deployment-wide, not per-user; there's no way
  for an individual GitHub login to land in a different tenant or a
  higher role than what's configured. On the self-signup path, the
  creator of a new organization is always made `admin` of it, and
  nothing else. If you need per-account variation, you need per-org SSO
  connections instead. See `enterprise/sso`.
