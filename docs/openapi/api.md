<!--
  This file IS the API description: swag's @description.markdown in
  internal/app/run.go loads it (via openapi-gen's --markdownFiles flag) into
  info.description, so `#` headings here become the leading sidebar
  sections of /docs and of `make api-docs-build`. Edit, then run
  `make openapi-gen` — nothing picks it up until the spec is regenerated.
-->

kurra is a caching gateway for package registries. This reference covers two
distinct HTTP surfaces served by the same binary:

- **kurra's own control-plane API** under `/api/v1`: tenants, tokens, users,
  upstreams, credentials, buckets, organizations, governance and usage. This
  is the API you write against, and it follows the conventions below
  everywhere.
- **the ecosystem pull-through routes**: npm, PyPI, NuGet, Go, Cargo, Maven,
  APT, Helm and the OCI Distribution Spec. These exist so real `npm`, `pip`,
  `go`, `cargo`, `mvn`, `apt`, `helm` and `docker` clients work against kurra
  unmodified, so their paths, payloads and error shapes are dictated by each
  upstream registry's own protocol, not by the conventions below. You
  normally point a package manager at them rather than calling them by hand.

# Authentication

Every route except `GET /healthz` and `GET /readyz`, the OAuth sign-in
endpoints and the Terraform service-discovery document requires a credential.
kurra accepts the same token three different ways, because each ecosystem's
real client sends it differently.

## Bearer token

`Authorization: Bearer <token>`: the control-plane API, npm, NuGet, Cargo, Go
and CI/CD tooling generally.

Tokens are minted through the API itself: `POST
/api/v1/tenants/{tenant_id}/service-principals/{service_principal_id}/tokens`
for a machine token owned by a service principal, or `POST /api/v1/me/tokens`
for a personal token a principal holding the `tokens:self` permission can
create for themselves (a bearer token also needs `tokens:write`). The very first token
comes from the server: a fresh deployment prints a one-time admin token on
startup. A token carries its tenant and role with it. There is no separate
tenant selector on the request.

## HTTP Basic

The same token goes in the **password** field; the username is ignored. This is
what `pip` (`https://user:<token>@host/pypi/simple/`), Maven's `settings.xml`
and classic Helm repositories (`helm repo add --username x --password <token>`)
send, none of which has a native bearer flow.

## Session cookie

The web console authenticates with a `kurra_session` cookie issued by the OAuth
sign-in flow instead of a token. Because a browser attaches that cookie to
cross-site requests automatically, every state-changing request (`POST`, `PUT`,
`PATCH`, `DELETE`) made with a session cookie must also send the
`X-Kurra-Session` header, or it is rejected with `403 forbidden`. Bearer-token
callers never need that header. Sessions are a console mechanism; use a token
for anything scripted.

# Base URLs and versioning

The control-plane API and every ecosystem route are served on kurra's own
host under the paths shown in this reference.

The OCI Distribution Spec routes (`/v2/...`) are the exception: they are
dispatched by `Host` header onto a Docker or Helm registry's own hostname
(mirror or hosted), never on kurra's own host. `docker pull <tenant-mirror-host>/image`
reaches them, `https://<kurra-host>/v2/...` does not.

`/api/v1` is the version, and it only moves for a breaking change: removing or
renaming a field, changing a field's type or meaning, or tightening validation
so a previously valid request now fails. Adding an optional field, an endpoint
or a new enum value is additive and happens under `v1`.

# Requests and responses

These rules hold for every `/api/v1` endpoint. The ecosystem routes follow
their own upstream protocol instead.

- **Every JSON key is `snake_case`**: request bodies, response bodies and
  query parameters, in both directions. Path parameters match
  (`{tenant_id}`, `{token_id}`, `{credential_id}`).
- **A single resource is returned bare**, with no envelope:
  `GET`/`POST`/`PUT` on one item responds with that object directly.
- **A collection is wrapped in `data`**: `{"data": [...]}`, never a bare JSON
  array. The envelope exists so pagination `meta` can be added later without
  reshaping existing list endpoints.
- **`204 No Content` means no body at all**: the normal success response for
  `DELETE`, and for a `PUT` that has nothing to return.
- **Timestamps are RFC 3339 UTC** in `created_at` / `updated_at`
  (`"2026-09-01T12:00:00Z"`).
- **IDs are opaque strings.** Don't parse them structurally.
- **Enums are lowercase `snake_case` strings** on the wire (`security_manager`,
  `bearer`). Permission keys are the one deliberate
  exception, shaped `resource:action` (`credentials:write`, `oci_images:read`).
- **Secrets are write-only.** A credential's secret is accepted on create and
  update and never appears in any response, including the response to the call
  that just set it.
- **Optional fields are omitted, not null.** An explicit `null` is reserved
  for fields where "cleared" is a distinct state from "not provided".

# Errors

Every non-2xx response from a `/api/v1` endpoint uses one envelope:

```json
{
  "error": {
    "code": "validation_error",
    "message": "role must be a system role (admin, security_manager, publisher, reader, auditor) or one of this tenant's own custom roles",
    "details": [
      {
        "field": "role",
        "message": "must be a system role (admin, security_manager, publisher, reader, auditor) or one of this tenant's own custom roles"
      }
    ]
  }
}
```

`code` is a small, stable vocabulary: the full list is below, and it's safe to
`switch` on. `message` is a human-readable sentence. `details` appears only on
validation failures where naming the offending field matters, and is omitted
entirely otherwise.

| Status | `code`                            | Meaning                                                                                                          |
| ------ | --------------------------------- | ---------------------------------------------------------------------------------------------------------------- |
| `400`  | `bad_request`                     | The body isn't valid JSON, or is structurally unusable. Reserved for requests the server can't parse.             |
| `401`  | `unauthorized`                    | Missing, malformed, invalid or revoked credential.                                                               |
| `403`  | `forbidden`                       | Authenticated but not permitted: wrong tenant or org, insufficient role, IP not allowlisted, missing CSRF header. |
| `403`  | `quota_exceeded`                  | A plan or license limit was reached (max tenants, max upstreams). Same status, distinct code, so "not yet, upgrade" is distinguishable from "never". |
| `404`  | `not_found`                       | No such resource, or none *for this caller*. A resource in another tenant is a `404`, never a `403`, so existence can't be probed across tenants.  |
| `409`  | `conflict`                        | Valid on its own but colliding with existing state: a hostname already claimed, a slug already taken.           |
| `422`  | `validation_error`                | Parsed fine, failed business validation: bad enum value, missing required field, contradictory combination.      |
| `429`  | `rate_limited`                    | A per-tenant rate or concurrency limit was hit. See below.                                                        |
| `500`  | `internal_error`                  | Unexpected server-side failure. `message` is always the fixed string `internal error`; the cause goes to kurra's logs, never to the client. |
| `502`  | `bad_gateway`                     | kurra acted as a gateway and the upstream registry failed, timed out, or returned something unparseable.          |

Ecosystem routes return their own protocol's error shape instead, for example
the OCI Distribution Spec's `{"errors":[{"code":...}]}` body. Matching the
foreign spec exactly is the correct behavior there.

# Rate limits

Per-tenant request-rate, burst and concurrency limits produce `429
rate_limited` with `Retry-After` (whole seconds) plus `X-RateLimit-Limit` and
`X-RateLimit-Remaining`. Back off for at least `Retry-After` before retrying.

# Pagination

List endpoints today return the full (naturally small) collection in `data`.
Any endpoint that grows unbounded takes cursor-based pagination
(`?cursor=<opaque>&limit=<n>`) and returns `meta` alongside `data`:

```json
{ "data": [], "meta": { "next_cursor": "...", "has_more": true } }
```

`next_cursor` is absent, not `null`, on the last page. Filtering and sorting
use plain query parameters named after the field they act on (`?ecosystem=npm`,
`?sort=created_at&order=desc`).

# Enterprise endpoints

Operations tagged **enterprise** exist only in kurra's enterprise build and
require a license entitling the relevant feature; on an OSS deployment they
aren't mounted at all. They are documented here alongside everything else
deliberately: one reference covers every deployment, so you never have to
work out which doc set matches the binary you're running. Most also carry the
`admin` tag, since they're part of the same `/api/v1` control plane and follow
all of its conventions.
