# Terraform — API reference

## Discovery

| Method | Path | Auth | Notes |
|---|---|---|---|
| `GET` | `/.well-known/terraform.json` | none | [Remote service discovery](https://developer.hashicorp.com/terraform/internals/remote-service-discovery). Points `providers.v1`/`modules.v1`/`login.v1` at kurra's own routes, built from the request itself so it works behind whatever host/port it's actually reached on. |

## Provider registry protocol

| Method | Path | Cached? | Notes |
|---|---|---|---|
| `GET` | `/terraform/providers/v1/{namespace}/{type}/versions` | no | Live-proxied version list. |
| `GET` | `/terraform/providers/v1/{namespace}/{type}/{version}/download/{os}/{arch}` | no | Live-proxied download-metadata; `download_url` rewritten to a signed archive URL. `shasums_url`/`shasums_signature_url` left pointing at the real upstream. |
| `GET` | `/terraform/providers/v1/archive/{namespace}/{type}/{version}/{os}/{arch}/{enc}` | yes | Cache-through. Self-authenticates off `{enc}` — see [auth.md](auth.md). |

## Module registry protocol

| Method | Path | Cached? | Notes |
|---|---|---|---|
| `GET` | `/terraform/modules/v1/{namespace}/{name}/{system}/versions` | no | Live-proxied version list. |
| `GET` | `/terraform/modules/v1/{namespace}/{name}/{system}/{version}/download` | no | Live-proxied; real protocol quirk — a `204` with the source in the `X-Terraform-Get` response header, not a JSON body. Rewritten only if the source is a plain `http(s)` URL. |
| `GET` | `/terraform/modules/v1/archive/{namespace}/{name}/{system}/{version}/{enc}` | yes | Cache-through, only reachable when the download-metadata step above rewrote a cacheable source. Self-authenticates off `{enc}`. |

## `terraform login` / `tofu login`

| Method | Path | Auth | Notes |
|---|---|---|---|
| `GET` | `/oauth/terraform/authz` | none | Validates the request and `302`s into the web console's `/dashboard/terraform-authorize` screen (`web/src/routes/terraform-authorize.tsx`), which does its own signed-in check (bouncing through sign-in and back if needed). This endpoint *is* the login step — see [auth.md](auth.md). |
| `POST` | `/oauth/terraform/authorize` | session cookie (or bearer token) + CSRF header, like any other `withAdminAuth` route | Called by the web console's confirmation screen, never the CLI. Mints a signed authorization code for the caller's principal and returns `{"redirect_uri": "..."}` — the CLI's loopback URL with `?code=&state=` appended, for the screen to navigate to. |
| `POST` | `/oauth/terraform/token` | authorization code, PKCE-verified | RFC 6749 §4.1.3 exchange; mints a brand-new `auth.Token`. Errors follow RFC 6749 §5.2's `{"error","error_description"}` shape. |

`/oauth/terraform/authorize` isn't part of the login.v1 spec — kurra's
discovery document never advertises it; it's purely the JSON action the
web console's own screen calls, following kurra's ordinary
`/api`-style auth and error conventions rather than the spec's form/
redirect shape the other two routes follow. No `logout.v1` in discovery,
and no dedicated revoke route for the *token* this flow issues — it's an
ordinary `auth.Token`, revoked the same way any other token is: `DELETE
/api/v1/tenants/{tenantID}/tokens/{tokenID}` (the *session* that
authorized issuing it has its own logout: `POST /oauth/logout`,
unrelated to this flow).

## Admin API

No Terraform-specific admin routes and no `/credentials` support (see
[data-model.md](data-model.md) for why) — only the generic token
management (`/api/v1/tenants/{tenantID}/tokens`) the login flow itself
issues into.
