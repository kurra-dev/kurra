# GitHub login: authentication and authorization

## Not OIDC: GitHub's classic OAuth2 authorization-code flow

There's no `id_token`, no discovery document, and no JWT signature
verification anywhere in this flow, despite the `docs/oidc/` folder
name. See [README.md](README.md) for why. Concretely:

1. `GET /oauth/github/login` redirects to
   `https://github.com/login/oauth/authorize` with kurra's
   `client_id`, the fixed `redirect_uri` (`KURRA_BASE_URL +
   /oauth/github/callback`), scope `read:user user:email` (plus
   `read:org` only when `KURRA_GITHUB_JOIN_ORGS` is set), and a random
   `state`.
2. `GET /oauth/github/callback` receives `code`+`state`, validates
   `state`, then `POST`s to `https://github.com/login/oauth/access_token`
   (`Accept: application/json`) to exchange `code` for an access token.
3. That access token calls `GET https://api.github.com/user`: the
   identity source. A follow-up `GET https://api.github.com/user/emails`
   supplies the verified addresses: the public `/user` email is used only
   if it appears among them, else the primary+verified address, else any
   verified one, else no email at all (an account that releases none can
   still log in; see [data-model.md](data-model.md)). If that call fails
   the public email is used as-is, except when `KURRA_GITHUB_JOIN_EMAIL_DOMAINS`
   is set, where the sign-in fails (retryable) rather than deny silently.
   With `KURRA_GITHUB_JOIN_ORGS` set, the scope above also includes
   `read:org` and `GET /user/memberships/orgs` is read (see below).
4. The resulting `(subject, email, profile)` resolves or provisions the
   kurra user (see "Provisioning" below) and signs in: creates an
   `internal/session`, sets its cookie, and redirects into the app.

## CSRF: the `state` cookie

`kurra_github_oauth_state` is a random 32-byte token, set `HttpOnly`
(not readable from JS) at step 1 and checked byte-for-byte against the
`state` query parameter at step 2, then immediately cleared: one-time
use, not a session cookie (it's what step 4 above is about to create).
This is the standard OAuth2 state-parameter mitigation: without it, an
attacker could trick a victim's browser into completing *the attacker's
own* GitHub authorization, binding the victim's kurra session to an
account they don't control (a login-CSRF). The cookie isn't marked
`Secure`: same posture as `enterprise/sso`'s equivalent cookie,
matching a deployment that may terminate TLS in front of kurra rather
than in kurra itself. (Contrast the `kurra_session` cookie a successful
login goes on to set, which *is* always `Secure`: see "Sessions"
below; this cookie carries no authority of its own, only a CSRF nonce.)

A second cookie, `kurra_github_oauth_next`, rides alongside it:
one-time-use the same way, but carrying a post-login redirect target
instead of a CSRF check. Set only from a `?next=` query parameter
`LoginHandler` validates as an app-relative path
(`isSafeRedirectPath`: never something that reads as absolute to a
browser, which an open-redirect-style `next` could otherwise turn into
sending a signed-in browser off-origin), it exists so a web-console
screen that needs a signed-in visitor and was reached signed-out can send
that visitor through this login and land back exactly where it
started: today, that's the web console's own sign-in bounce generally,
and specifically `terraform login`'s `/dashboard/terraform-authorize`
screen (see `docs/terraform/auth.md`) when `next` arrives here already
carrying that path. `CallbackHandler` re-validates it rather than trusting
`LoginHandler`'s own check, the same defense-in-depth posture as
`terraformValidRedirectURI` re-checking a redirect_uri server-side
instead of trusting what the client claims. `next` only ever applies to
the direct-sign-in outcome below: a login that instead redirects to
onboarding or select-organization carries the identity through a
different signed token, and `next` is dropped (the caller wasn't signed
in yet anyway, so there was nothing to bounce back to).

**No PKCE.** Unlike `terraform login`'s login.v1 dance
(`docs/terraform/auth.md`), which authenticates a *public* client (the
Terraform CLI, which can't keep a secret, so PKCE is what stops a stolen
authorization code from being redeemed by anyone but the process that
initiated the request), this flow authenticates a *confidential*
client: kurra itself holds `KURRA_GITHUB_CLIENT_SECRET`, presented at
the token-exchange step, which is what GitHub actually checks. PKCE
protects a client that can't hold a secret; this one can.

## Fixed `redirect_uri`, not per-request

Every other rewritten-URL surface in kurra (`api.SelfBaseURL`) derives
its own base URL from the incoming request's `Host` header, per
request. This flow deliberately doesn't: GitHub checks a submitted
`redirect_uri` against exactly what's registered on the OAuth App, so
it has to be one fixed, operator-configured value
(`KURRA_BASE_URL`) known before any redirect is ever issued: not
something that could vary with whatever `Host` a request happens to
arrive with. `enterprise/sso`'s OIDC/SAML connections make the same
choice for the same reason.

## Identity: GitHub's numeric user ID, never the login/username

`Identity.ExternalSubject` is `strconv.FormatInt(user.ID, 10)`, GitHub's
stable numeric account ID, not `user.login` (the `@username`).
GitHub logins can be renamed; a returning user whose identity were
keyed on `login` could silently be treated as a *different* account (or
worse, collide with someone who since claimed the old name) the moment
they renamed themselves. The numeric ID never changes for the life of
the account. The login/name/avatar *are* still stored, as a
best-effort display profile refreshed on every login (see
[data-model.md](data-model.md)), but never as the identity key.

## Provisioning: what `provision` decides

Once the account (subject, email, verified emails, profile) is
resolved, `provision` picks exactly one of these outcomes, checked in
this order:

1. **Returning identity, one organization**: `GetIdentity` finds a row;
   its user belongs to exactly one organization. Sign straight in.
2. **Returning identity, more than one organization**: same lookup,
   but `ListOrganizationsForUser` returns more than one record (an
   invite elsewhere, or a self-created additional org). Redirect to the
   select-organization screen instead of guessing.
3. **Brand-new identity, admitted by the join policy**: no existing
   `github_identities` row, an email (an account without one is refused
   with `ErrEmailRequired` first), and a default tenant configured. The
   account is admitted when it
   matches any of `KURRA_GITHUB_JOIN_USERS` (numeric id or login),
   `_JOIN_EMAIL_DOMAINS` (a *verified* address whose domain, after the
   last `@`, equals an entry exactly), or `_JOIN_ORGS` (an active `admin`
   or `member` of the organization, from `GET /user/memberships/orgs`,
   read in full up to 500 organizations), or when `_JOIN_ANY` is set.
   Matching is ASCII-only (no Unicode case folding), and any failure to
   decide (GitHub unreachable, rate limited, too many organizations) is
   an error page, never an admission. If the memberships are unreadable
   (403/404: missing `read:org`, an organization restricting the app) the
   organization rule simply does not match, and kurra logs a warning.
   Admission provisions into the one fixed tenant/role, deployment-wide,
   matching the same one-fixed-role simplification
   `enterprise/sso.Connection.DefaultRole` applies per-connection, just
   applied once here since there's only one GitHub App configured. The
   span carries `githubauth.join_rule` and kurra logs `github join
   admitted` with the rule, login and id (never the email or token).
4. **Brand-new identity, not admitted, with a pending invite or with
   `KURRA_GITHUB_ALLOW_SIGNUP=true` (SaaS only)**: redirect to the onboarding
   screen. A pending invite is one keyed to this GitHub login **and**
   bound to this account's numeric id (`invitesFor`); the screen offers
   it for explicit acceptance (it never joins by itself) and, only with
   self-signup, the option to create its own Organization + Tenant, as
   its Admin. A failure to read the invite store is an error page, not a
   deny.
5. **Brand-new identity, none of the above**: `403 Forbidden`; the
   deployment is invite-only for this account. The refusal is recorded
   as an `auth.failure` audit event ("github login refused", login and
   GitHub id).

Before outcome 3, every edition but SaaS checks for an **organization
with no owner yet**: the first brand-new identity to sign in claims it,
becoming the organization's owner and an admin of the seeded tenant (or
`KURRA_GITHUB_DEFAULT_TENANT_ID`), with no invite or join rule. The claim
takes a Postgres advisory lock, so of racing first sign-ins exactly one
wins; the rest, and every later account, carry on through outcomes 3–5.
It is recorded as an `organization.owner_claim` audit event. A fresh
deployment reachable by strangers should therefore be signed into by its
operator before it is exposed.

`DefaultTenantID` admits nobody on its own: only the join policy does,
so an explicit `KURRA_GITHUB_DEFAULT_TENANT_ID` with no `_JOIN_*` rule
is an invite-only deployment, and kurra logs a warning at startup.
`AllowSignup` never routes an account into the default tenant: it only
decides what an account nothing admits is offered. Returning identities
(outcomes 1 and 2) are never re-checked against the join policy; it
decides who may *join*, not who keeps an account they have.

Outcome 3 provisions synchronously inside the callback, the same
one request: nothing survives a browser round trip. Outcomes 2 and 4
can't: there's a human decision to make first (which organization; what
to name a new one, or whether to accept an invite), so a signed,
expiring, single-use token
(`SelectOrganizationToken`/`OnboardingToken`: HMAC'd, 15-minute TTL,
the same shape `internal/api/terraform_oauth.go`'s authorization codes
use) carries the resolved-but-not-yet-provisioned identity across that
gap. See [flows.md](flows.md) for the full sequence of each and
[api.md](api.md) for the token-consuming endpoints.

A returning identity's tenant/role is always read live off its current
membership, never re-derived from `Config` at login time: an
operator changing `KURRA_GITHUB_DEFAULT_ROLE`/`_DEFAULT_TENANT_ID` and
restarting only affects the *next brand-new* signup, never an
already-provisioned account. Changing a provisioned user's role/tenant
after the fact is an ordinary admin-API operation, the same as for any
other user.

## Sessions: sign-in creates one, logout ends it

A successful login (direct, or via onboarding/select-organization)
creates a server-side `internal/session` row and sets its cookie:

- **Cookie**: `kurra_session`, `Secure`, `HttpOnly`, `SameSite=Lax`:
  always, no `http://` carve-out (unlike the OAuth `state`/`next`
  cookies above, this one carries real session authority). It holds
  only the opaque session id, never role or tenant: a stale cookie
  can't carry stale permissions; every request re-resolves the
  principal's role live from current membership.
- **CSRF**: `SameSite=Lax` alone doesn't stop every cross-origin
  state-changing request, so every `POST`/`PUT`/`PATCH`/`DELETE`
  authenticated via this cookie additionally requires the
  `X-Kurra-Session` header (any non-empty value): there's no CORS
  middleware in front of kurra, so a genuine cross-origin request can't
  attach a custom header without a preflight that would fail anyway. A
  bearer-token request needs no such header, since a token is never
  attached to a request automatically the way a cookie is.
- **Lifetime**: bounded by `KURRA_SESSION_MAX_LIFETIME` (default 30
  days, absolute, regardless of activity) and
  `KURRA_SESSION_IDLE_TIMEOUT` (default 24h since last use): both
  overridable per organization via its ordinary settings
  (`session_idle_timeout_minutes`/`session_max_lifetime_minutes`),
  resolved once at session-creation time and stored on the session row
  itself.
- **Logout**: `POST /oauth/logout` revokes the session server-side
  (idempotent) and clears the cookie. See [api.md](api.md). There's
  also a force-revoke path for an admin ending someone else's sessions
  entirely (role change, offboarding): `DELETE
  /api/v1/tenants/{tenantID}/users/{userID}/sessions`.

This is a **deliberate split** from kurra's other two login flows
(`enterprise/sso`, `terraform_oauth.go`'s login.v1 bridge): those still
end in a long-lived `auth.Token` handed back exactly once, because
neither has a browser to leave signed into anything: a CLI or a
non-interactive SAML/OIDC callback has nothing to render a cookie
into. GitHub login is the one flow with a browser sitting in front of a
web console the whole time, so it signs that browser in directly instead
of making the human copy-paste a token to use it. Minting a `kurra_...`
token is still possible once signed in: it's a separate, ordinary
in-app action from the Tokens screen (`POST
/api/v1/tenants/{tenantID}/tokens`), independent of any session; either
credential can be revoked without affecting the other.

## HA note

The `state`/`next` cookies are ordinary HTTP cookies round-tripped
through the browser (not server-side memory), so the OAuth round trip
itself works correctly behind a load balancer with no sticky sessions.
The `OnboardingToken`/`SelectOrganizationToken` single-use tracking
works behind a load balancer too: each token's nonce is recorded in the
shared `oauth_consumed_codes` table (the store the Terraform login codes
use), so a token redeems once across every replica and restart. If that
store is unavailable the token is refused (`500`), never allowed
through. Tokens only verify across replicas when `KURRA_URL_SIGNING_KEY`
is set (see below).

A select-organization session is dated at the GitHub sign-in that
produced the token, so a revocation written since then ends it. A
session derived from another user's sign-in (a cross-organization tenant
switch, an add-organization onboarding) records that user as its root,
and revoking the root user ends it too.

Separately, the signature itself only verifies across instances if
`KURRA_URL_SIGNING_KEY` is set: left unset, each process falls back to
a random key generated once at startup (logged as a warning), and an
onboarding/select-organization token signed by the instance that
handled the callback would fail signature verification (`"invalid
token signature"`) on a different instance that happens to serve the
follow-up `GET`/`POST`. `KURRA_GITHUB_CLIENT_SECRET`/`KURRA_BASE_URL`
have no such gap: always ordinary operator-supplied config, identical
across replicas by construction. A multi-instance deployment behind a
load balancer with no sticky sessions must set `KURRA_URL_SIGNING_KEY`
for this reason (it also keys `terraform login`'s equivalent codes;
see `docs/terraform/auth.md`).
