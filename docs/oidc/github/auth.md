# GitHub login — authentication and authorization

## Not OIDC — GitHub's classic OAuth2 authorization-code flow

There's no `id_token`, no discovery document, and no JWT signature
verification anywhere in this flow, despite the `docs/oidc/` folder
name — see [README.md](README.md) for why. Concretely:

1. `GET /oauth/github/login` redirects to
   `https://github.com/login/oauth/authorize` with kurra's
   `client_id`, the fixed `redirect_uri` (`KURRA_BASE_URL +
   /oauth/github/callback`), scope `read:user user:email`, and a random
   `state`.
2. `GET /oauth/github/callback` receives `code`+`state`, validates
   `state`, then `POST`s to `https://github.com/login/oauth/access_token`
   (`Accept: application/json`) to exchange `code` for an access token.
3. That access token calls `GET https://api.github.com/user` — the
   identity source. If the account's email is private (`email: null`),
   a follow-up `GET https://api.github.com/user/emails` looks for the
   primary+verified address, falling back to any verified one, falling
   back to no email at all (an account that releases neither can still
   log in — see [data-model.md](data-model.md)).
4. The resulting `(id, email)` provisions the kurra user and signs in —
   creates an `internal/session`, sets its cookie, and redirects into the
   app (`Handler.signIn`) — see "Provisioning" below.

## CSRF: the `state` cookie

`kurra_github_oauth_state` is a random 32-byte token, set `HttpOnly`
(not readable from JS) at step 1 and checked byte-for-byte against the
`state` query parameter at step 2, then immediately cleared — one-time
use, not a session cookie (it's what step 4 above is about to create).
This is the standard OAuth2 state-parameter mitigation: without it, an
attacker could trick a victim's browser into completing *the attacker's
own* GitHub authorization, binding the victim's kurra session to an
account they don't control (a login-CSRF). The cookie isn't marked
`Secure` — same posture as `enterprise/sso`'s equivalent cookie,
matching a deployment that may terminate TLS in front of kurra rather
than in kurra itself.

A second cookie, `kurra_github_oauth_next`, rides alongside it —
one-time-use the same way, but carrying a post-login redirect target
instead of a CSRF check. Set only from a `?next=` query parameter
`LoginHandler` validates as an app-relative path
(`isSafeRedirectPath` — never something that reads as absolute to a
browser, which an open-redirect-style `next` could otherwise turn into
sending a signed-in browser off-origin), it exists so a web-console
screen that needs a signed-in visitor and was reached signed-out can send
that visitor through this login and land back exactly where it
started — today, that's the web console's own sign-in bounce generally,
and specifically `terraform login`'s `/dashboard/terraform-authorize`
screen (see `docs/terraform/auth.md`) when `next` arrives here already
carrying that path. `CallbackHandler` re-validates it rather than trusting
`LoginHandler`'s own check, the same defense-in-depth posture as
`terraformValidRedirectURI` re-checking a redirect_uri server-side
instead of trusting what the client claims.

**No PKCE.** Unlike `terraform login`'s login.v1 dance
(`docs/terraform/auth.md`), which authenticates a *public* client (the
Terraform CLI, which can't keep a secret, so PKCE is what stops a stolen
authorization code from being redeemed by anyone but the process that
initiated the request) — this flow authenticates a *confidential*
client: kurra itself holds `KURRA_GITHUB_CLIENT_SECRET`, presented at
the token-exchange step, which is what GitHub actually checks. PKCE
protects a client that can't hold a secret; this one can.

## Fixed `redirect_uri`, not per-request

Every other rewritten-URL surface in kurra (`api.SelfBaseURL`) derives
its own base URL from the incoming request's `Host` header, per
request. This flow deliberately doesn't: GitHub checks a submitted
`redirect_uri` against exactly what's registered on the OAuth App, so
it has to be one fixed, operator-configured value
(`KURRA_BASE_URL`) known before any redirect is ever issued — not
something that could vary with whatever `Host` a request happens to
arrive with. `enterprise/sso`'s OIDC/SAML connections make the same
choice for the same reason.

## Identity: GitHub's numeric user ID, never the login/username

`Identity.ExternalSubject` is `strconv.FormatInt(user.ID, 10)` — GitHub's
stable numeric account ID — not `user.login` (the `@username`).
GitHub logins can be renamed; a returning user whose identity were
keyed on `login` could silently be treated as a *different* account (or
worse, collide with someone who since claimed the old name) the moment
they renamed themselves. The numeric ID never changes for the life of
the account.

## Provisioning: one fixed tenant/role, deployment-wide

Every successful login provisions into `KURRA_GITHUB_DEFAULT_TENANT_ID`
/`KURRA_GITHUB_DEFAULT_ROLE` — there is no per-user or per-organization
variation, matching the same one-fixed-role simplification
`enterprise/sso.Connection.DefaultRole` applies per-connection, just
applied once, deployment-wide, since there's only one GitHub App
configured. First login for a given GitHub account creates a
`tenancy.User` + `Membership` + a `github_identities` row (see
[data-model.md](data-model.md)); every subsequent login from the same
account reuses that user and mints a fresh token for it — the
provisioned user is never re-created, but a **new token is minted every
time**, same as re-running `terraform login` mints a new token rather
than reusing an old one.

## No session, no logout — same posture as every login flow here

A login ends in an ordinary `auth.Token`, rendered exactly once (JSON
for a client that sends `Accept: application/json`, an HTML page
otherwise — see [api.md](api.md)) — not a cookie, not a server-side
session. There's nothing for a logout endpoint to end; revoking access
means revoking that specific token (`DELETE
/api/v1/tenants/{tenantID}/tokens/{tokenID}`), the same way any other
token is revoked. See `internal/api/terraform_oauth.go`'s package doc
and `enterprise/sso.Handler`'s doc for the same design applied to
kurra's other two login flows.

## HA note

The `state` cookie is the only per-login state this flow keeps, and
it's an ordinary HTTP cookie round-tripped through the browser — not
server-side memory — so it works correctly behind a load balancer with
no sticky sessions, unlike `terraform login`'s in-memory
authorization-code nonce set (`docs/terraform/data-model.md`). The one
thing that does need to be consistent across replicas is
`KURRA_GITHUB_CLIENT_SECRET`/`KURRA_BASE_URL` themselves — ordinary
operator-supplied config, not derived or generated per-process, so this
isn't actually a gap in practice.
