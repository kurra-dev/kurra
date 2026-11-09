# GitHub login: API reference

The `/oauth/github/*` routes are only registered at all when the
feature is configured. See [README.md](README.md#4-configure-kurra).
None of them exist (plain 404) on an unconfigured deployment; there's no
way to probe whether GitHub login is available without a successful
`KURRA_GITHUB_*` setup. `POST /oauth/logout` is registered independently
whenever a session store is configured at all (`deps.Sessions != nil`),
regardless of GitHub login specifically. See [auth.md](auth.md).

| Method | Path | Auth | Notes |
|---|---|---|---|
| `GET` | `/oauth/github/login` | none | Sets the CSRF `state` cookie (and an optional `next` cookie) and redirects to `https://github.com/login/oauth/authorize`. |
| `GET` | `/oauth/github/callback` | GitHub `code`+`state`, validated inline | The OAuth App's registered callback. Exchanges `code`, calls the GitHub API for identity, provisions/resolves the user, and either signs in directly or redirects to one of the two screens below. |
| `GET` | `/oauth/github/onboarding` | onboarding token in the `X-Kurra-Token` header | Read-only: decodes the token without consuming it, for the "create your organization" screen to render who's signing in. Never accepted in the query string; the response is `Cache-Control: no-store`. |
| `POST` | `/oauth/github/onboarding` | onboarding `token` in body | Consumes the token, creates a new Organization + Tenant (+ User + Identity, unless the token already carries an existing user), and signs in. |
| `GET` | `/oauth/github/select-organization` | select-organization token in the `X-Kurra-Token` header | Read-only: decodes the token and lists every organization the identity currently has live membership in. Never accepted in the query string; the response is `Cache-Control: no-store`. |
| `POST` | `/oauth/github/select-organization` | select-organization `token` in body | Consumes the token and signs into a tenant within the chosen `organization_id`: membership is re-verified server-side, never trusted from the request. |
| `POST` | `/oauth/github/select-organization/new-organization` | select-organization `token` in body | Consumes the select-organization token and mints a fresh onboarding token (carrying the caller's existing user id), for the picker's "+ Create a new organization" action. |
| `POST` | `/oauth/logout` | `kurra_session` cookie + `X-Kurra-Session` header | Revokes the current session and clears the cookie. |

## `GET /oauth/github/callback`: success

Signs the browser in and redirects: there is no JSON response and no
content negotiation on this route; it's only ever hit by a browser
mid-redirect, never a programmatic client (contrast
`internal/api/terraform_oauth.go`'s login, which does have to serve a
non-browser caller):

| Outcome | Response |
|---|---|
| Returning identity, one organization; a brand-new identity claiming an organization that has no owner yet (every edition but SaaS); or a brand-new identity the join policy (`KURRA_GITHUB_JOIN_*`) admits | `302` to the validated `next` cookie if one was set, else `/dashboard/`. `Set-Cookie: kurra_session=...` (`Secure`, `HttpOnly`, `SameSite=Lax`). |
| Brand-new identity not admitted, with a pending invite bound to its GitHub id, or with self-signup enabled | `302` to `/dashboard/onboarding#token=<signed onboarding token>`, no session yet. |
| Returning identity with live membership in more than one organization | `302` to `/dashboard/select-organization#token=<signed select-organization token>`, no session yet. |

The token rides in the URL fragment, which browsers never send to a server, proxy or log or put in a `Referer`; the console reads it
into memory, removes it from the address, and sends it to the two `GET` lookups below in the `X-Kurra-Token` header.

A token that was minted the old way (a long-lived `kurra_...` API token
handed back once on login) is **not** produced by this flow. Minting
one is a separate, in-app action from the web console's Tokens screen
(`POST /api/v1/tenants/{tenantID}/tokens`) once signed in.

## `GET`/`POST /oauth/github/onboarding`

**`GET`** (read-only, non-consuming):

```json
{
  "login": "octocat",
  "name": "The Octocat",
  "avatar_url": "https://avatars.githubusercontent.com/u/583231",
  "has_existing_membership": false,
  "can_create_organization": true
}
```

`can_create_organization` is `false` on an invite-only deployment
(`KURRA_GITHUB_ALLOW_SIGNUP` off, and always outside SaaS): `POST` is refused there, so the
screen offers only the pending invite (also returned, as
`pending_invite`, when one exists).

`has_existing_membership` is `true` when this token was minted for an
already-signed-in identity adding an *additional* organization (via
`/oauth/github/select-organization/new-organization` or the switcher's
`POST /api/v1/me/organizations/onboarding-token`), rather than a
brand-new GitHub identity.

**`POST`**, body:

```json
{ "token": "...", "org_name": "Acme Inc", "tenant_name": "Production" }
```

| Status | When |
|---|---|
| `200` `{"ok": true}` | Success. `Set-Cookie: kurra_session=...`. |
| `400` | Malformed request body. |
| `422` `validation_error` | `org_name`/`tenant_name` empty, or `token` invalid/expired/already-used: each as a `FieldError` on the relevant field. |
| `500` `internal_error` | Organization/tenant/user creation or session creation failed after a valid token was consumed: the token is spent either way; see [flows.md](flows.md#failure-partway-through). Also returned, with the token left unspent, when the shared single-use store is missing or failing: the request is refused rather than allowed through. |

## `GET`/`POST /oauth/github/select-organization`

**`GET`** (read-only, non-consuming):

```json
{
  "login": "octocat",
  "name": "The Octocat",
  "avatar_url": "https://avatars.githubusercontent.com/u/583231",
  "organizations": [
    { "id": "org_1", "name": "Acme Inc", "role": "admin", "tenant_count": 2 },
    { "id": "org_2", "name": "Contoso", "role": "reader", "tenant_count": 1 }
  ]
}
```

Queried live against current membership on every call, not read from
the token: membership can change between the original callback and
this screen loading.

**`POST`**, body:

```json
{ "token": "...", "organization_id": "org_1" }
```

| Status | When |
|---|---|
| `200` `{"ok": true}` | Success. `Set-Cookie: kurra_session=...`. |
| `400` | Malformed request body. |
| `404` `not_found` | The identity has no live membership in `organization_id`: re-verified server-side regardless of what the token or request claims. |
| `422` `validation_error` | `token` invalid/expired/already-used. |
| `500` `internal_error` | Listing tenants or creating the session failed, or the shared single-use store is missing or failing (the request is refused). |

The session this creates is dated at the GitHub sign-in that produced the token, not at the moment of the choice, so a
revocation of that user since the sign-in ends it.

## `POST /oauth/github/select-organization/new-organization`

Body: `{ "token": "..." }`. Success: `200 {"onboarding_token": "..."}`:
hand this straight to `GET`/`POST /oauth/github/onboarding` as if it
were the token from a brand-new signup. `422 validation_error` if the
select-organization token is invalid/expired/already-used. `500 internal_error` if the shared single-use store is missing or failing.

## Failure responses

`/oauth/github/login` and `/oauth/github/callback` predate the rest of
this API and still return plain-text bodies (`c.String`), meant to be
read by a human mid-login in a browser, not parsed by a client:

| Status | When |
|---|---|
| `400` | Missing/mismatched `state` cookie; GitHub returned `?error=...` (the user denied authorization, or GitHub itself rejected the request); the code exchange failed (invalid/expired code, or GitHub returned an OAuth error). |
| `403` | A brand-new GitHub identity that no `KURRA_GITHUB_JOIN_*` rule admits, with no pending invite bound to its GitHub id, and `KURRA_GITHUB_ALLOW_SIGNUP` off: the deployment is invite-only for it. Also recorded as an `auth.failure` audit event. |
| `502` | The GitHub API call itself failed (network error, non-`200` from `api.github.com`): distinct from `400` since this is kurra→GitHub failing, not the browser→kurra request being malformed. |
| `500` | A generic branded HTML error page (`writeInternalErrorPage`): provisioning or session creation failed after a valid identity was already resolved. The real error is only logged server-side, never shown to the browser. |

## `POST /oauth/logout`

Requires the `X-Kurra-Session` header (any non-empty value) on top of
the `kurra_session` cookie: the same CSRF requirement every
state-changing session-authenticated request has, see
[auth.md](auth.md). Revokes the session server-side (best-effort,
idempotent: an already-gone session is exactly what a successful
logout leaves behind anyway) and clears the cookie. Always `204 No
Content` on success; `403` if the header is missing.

## Revoking access this flow granted

There's no dedicated "revoke this GitHub login" route; revoke whatever
the login actually created:

- **The current session**: `POST /oauth/logout` above, or from another
  browser/device, `DELETE /api/v1/me/sessions/{sessionID}` (list them
  first with `GET /api/v1/me/sessions`) or `DELETE
  /api/v1/me/sessions` to revoke every session but the current one.
  These session, activity and invite routes need a browser session; a
  bearer token gets `403`. `GET /api/v1/me/tokens` and `DELETE
  /api/v1/me/tokens/{tokenID}` accept a session of any role or a bearer
  token holding `tokens:self`, and any bearer token may revoke itself.
- **Every session for a user** (an admin force-logging-out someone
  else, e.g. on role change or offboarding): `DELETE
  /api/v1/tenants/{tenantID}/users/{userID}/sessions`.
- **A `kurra_...` API token** minted separately from the Tokens screen
  after signing in: the ordinary token-management route, `DELETE
  /api/v1/tenants/{tenantID}/tokens/{tokenID}`, unaffected by
  revoking a session, since a token and a session are independent
  credentials once issued.

Revoking a session or token never deletes the underlying
`github_identities` row: the next GitHub login from the same account
is treated as a *returning* login (a fresh session, no reprovisioning),
not a brand-new one. See [data-model.md](data-model.md).
