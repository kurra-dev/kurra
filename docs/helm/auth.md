# Helm — authentication and authorization

Three separate auth wrappers cover Helm traffic, matching
the architecture doc's "each ecosystem owns its own auth wrapper"
pattern — a scheme change for one can't silently start being accepted (or
required) by another.

## Admin API — `withAdminAuth`

Every `/api/v1/tenants/{tenantID}/...` route (mirror and virtual-registry
CRUD, chart upload) requires a plain `Authorization: Bearer <token>`,
verified against `auth.TokenStore`, then `sameTenant` checks the token's
own `tenant_id` matches the `{tenantID}` in the path. RBAC on top of that
is per-route:

| Action | Role required |
|---|---|
| List / get a mirror or virtual registry, list charts | `read_only` |
| Create/delete a mirror, create/delete a virtual registry | `admin` |
| Upload a chart to a virtual registry's classic catalog | `member` |

## OCI wire protocol — `withOCIAuth`

Both a mirror's and a virtual registry's `/v2/*` routes share this exact
middleware — same code, so authenticating against a mirror and a virtual
registry looks identical to a client. It accepts either a bearer token
(`Authorization: Bearer <token>`) or an HTTP Basic password
(`docker`/`helm login` sends the password as the credential, username
ignored) and verifies it as a cachegate token either way.

An unauthenticated or invalid request gets a real distribution-spec
challenge, not a generic 401:

```
WWW-Authenticate: Bearer realm="https://<host>/v2/token",service="<host>"[,scope="repository:<repo>:<actions>"]
```

`scope` is included whenever the request names a repository (everything
except the bare `/v2/` probe and `/v2/token` itself) and `<actions>` is
`pull` for read requests, `pull,push` for `POST`/`PUT`. A real client
follows this to `GET/POST /v2/token`, authenticates there (typically
Basic), and gets back a token it then replays as `Authorization: Bearer`.

**`/v2/token` doesn't mint a new token.** `auth.Token`/`api_tokens` has no
expiry column, and a real client re-hits this endpoint roughly once per
repository scope it touches — persisting a fresh row per exchange would
leave an unbounded, unrevoked trail for ordinary pull/push traffic.
Instead it re-verifies whatever credential `withOCIAuth` already extracted
and echoes that same plaintext back as the `token`/`access_token`, with an
informational `expires_in: 3600` — the value doesn't actually expire
server-side, it's just what a client caches it for before re-requesting.
RBAC and revocation are therefore identical regardless of which path
(direct Basic-as-token, or challenge-then-token-exchange) a client took to
get there — it's the same token either way. `scope` in the
challenge/response is for client interop only, not enforced: cachegate's
own tokens stay tenant/project/role-scoped, not repository-scoped.

This is verified live for Helm specifically: `helm registry login
<mirror-host> -u cachegate --password-stdin --plain-http`, with `--debug`,
shows the real `GET /v2/` → `401` → `GET /v2/token` (Basic) → `200` →
`GET /v2/` (Bearer) → `200` round trip — see `tests/helm/README.md`.

### RBAC on the OCI routes

Right after `withOCIAuth` (and before `tenantRateLimit`/the handler),
both `ociEngine` and `helmRegistryEngine` insert `requireHostTenant
(resourceTenantID)` — a 403 if the authenticated principal's own
`tenant_id` doesn't match the `TenantID` on the `upstream.Upstream` or
`helmregistry.Registry` that `Host` resolved to. `Host`-header routing
picks the resource purely off the hostname, with no tenant in the path
the way admin routes have `{tenantID}`, so this is what stops a valid
token from tenant A authenticating successfully against tenant B's
mirror or virtual registry just because it resolved by hostname. A
mismatch is a 403, not a 401 challenge — a 401 would just send a real
client back through `/v2/token`, which echoes the same (valid, just
wrong-tenant) token back, looping forever.

On top of that tenant check, RBAC gates the *fetch* path directly for
writes (`ociRequirePush`, reused unchanged by the virtual-registry
dispatcher): any manifest/blob `PUT` or upload-init `POST` requires
`member` or above. Pull (every `GET`) only needs a valid, same-tenant
token — matching every other ecosystem's fetch path.

## Classic wire protocol — `withHelmClassicAuth`

`GET /index.yaml` and `GET /charts/{name}/{version}.tgz` require plain
HTTP Basic (password = cachegate token, username ignored), then the same
`requireHostTenant` check as the OCI routes — classic Helm repos have no
bearer-challenge flow the way OCI does; `helm repo add ... --username x
--password <token>` just sends Basic on every request. There's no RBAC
gate here beyond token validity + tenant match: these are both read
paths (the write path is the admin API's multipart upload, gated
`member`+ there instead).

## What's *not* enforced

- **`scope` in the OCI challenge/token exchange is cosmetic.** It's
  echoed for client interop (some clients log or display it) but nothing
  server-side restricts a token to the repository it names — only to the
  registry's owning tenant, via `requireHostTenant` above.
- **No per-repository RBAC.** A `member`-role token valid for the
  resolved registry's tenant can push to *any* repository path on it —
  scoping is tenant-wide, not repository-wide.
