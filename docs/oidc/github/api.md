# GitHub login — API reference

Both routes are only registered at all when the feature is configured —
see [README.md](README.md#4-configure-kurra). Neither route exists
(plain 404) on an unconfigured deployment; there's no way to probe
whether GitHub login is available without a successful `KURRA_GITHUB_*`
setup.

| Method | Path | Auth | Notes |
|---|---|---|---|
| `GET` | `/oauth/github/login` | none | Sets the CSRF `state` cookie and redirects to `https://github.com/login/oauth/authorize`. This endpoint *is* the start of the login step — see [auth.md](auth.md). |
| `GET` | `/oauth/github/callback` | GitHub `code`+`state`, validated inline | The OAuth App's registered callback. Exchanges `code`, calls the GitHub API for identity, provisions/mints a token, and renders it. |

## Response shape

`GET /oauth/github/callback`'s success response is content-negotiated
off the request's `Accept` header (`gin.Context.NegotiateFormat`):

- **`Accept: application/json`** (or any client that prefers it over
  HTML — a real browser navigating a redirect chain never sends this,
  so this path is for a scripted/programmatic caller):

  ```json
  {
    "ID": "...",
    "TenantID": "...",
    "ProjectID": "",
    "Name": "github-login",
    "Role": "member",
    "Plaintext": "cg_...",
    "CreatedAt": "2026-09-01T12:00:00Z"
  }
  ```

  (This is `auth.Token` marshaled with no `json` struct tags — the same
  shape every other token-issuing route returns, e.g. `POST
  /api/v1/tenants/{tenantID}/tokens`. `Name` is always the literal
  string `"github-login"`, so a token minted through this flow is
  identifiable in a token listing.)

- **Otherwise (a real browser)** — an HTML page with the token rendered
  once inside a `<pre>` block, plain text, meant to be copy-pasted. Not
  styled or scripted beyond that — see `enterprise/sso`'s equivalent
  page for the same shape applied to SAML/OIDC.

## Failure responses

Every failure mode returns a plain-text body (`c.String`), not JSON,
regardless of `Accept` — these are meant to be read by a human mid-login
in a browser, not parsed by a client:

| Status | When |
|---|---|
| `400` | Missing/mismatched `state` cookie; GitHub returned `?error=...` (the user denied authorization, or GitHub itself rejected the request); the code exchange failed (invalid/expired code, or GitHub returned an OAuth error); the GitHub API responded with no usable `id`. |
| `502` | The GitHub API call itself failed (network error, non-`200` from `api.github.com`) — distinct from `400` since this is kurra→GitHub failing, not the browser→kurra request being malformed. |
| `500` | Provisioning failed after a valid identity was already resolved — a database error creating the user/membership/identity row, or minting the token. |

## Revoking a token this flow issued

No dedicated revoke/logout route — see [auth.md](auth.md)'s "no
session, no logout" section. Use the ordinary token-management route,
scoped to whatever tenant the token was minted into
(`KURRA_GITHUB_DEFAULT_TENANT_ID`):

```
DELETE /api/v1/tenants/{tenantID}/tokens/{tokenID}
```
