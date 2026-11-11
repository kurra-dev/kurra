# Kurra — REST API Standards

Normative rules for Kurra's own HTTP API — how it's cased, shaped, and how
it fails. Heavily inspired by Postman's [REST API best
practices](https://blog.postman.com/rest-api-best-practices/), narrowed to
what this repo needs to enforce and adapted to what already exists here.

The goal is boring: every endpoint should read as if the same engineer
designed it. A caller should never have to check which handler they're
hitting to guess whether a field is `snake_case` or `camelCase`, whether a
failure comes back as a plain string or a JSON body, or whether a missing
resource is a 404 here and a 400 there. Where this document and existing
code disagree, this document wins for anything new or touched — see
"Existing deviations" at the end (currently empty; the standard is fully
applied as of the 2026-09-07 audit).

## Scope

This applies to Kurra's own control-plane API: everything mounted under
`/api/v1` in [`internal/api/router.go`](../internal/api/router.go) (tenant,
token, user, upstream, credential, bucket, organization/settings
CRUD — `admin.go`, `bucket.go`, and anything an enterprise module adds via
`Deps.ExtendRoutes`), plus any future Kurra-native endpoint.

It does **not** govern the ecosystem adapter routes — `npm.go`, `pypi.go`,
`nuget.go`, `gomod.go`, `cargo.go`, `maven.go`, `oci.go`, `terraform.go`.
Those exist specifically so real `npm`/`pip`/`docker`/`terraform`/etc.
clients work against Kurra unmodified, which means their request/response
shape, casing, and error format are dictated by the upstream registry's own
spec (e.g. the OCI Distribution Spec's `{"errors":[{"code":...}]}` body),
not by us — matching the foreign spec exactly is the correct behavior
there, even where it contradicts this document. If a Kurra-specific
extension is bolted onto one of those handlers (an admin action reachable
only through Kurra, not part of the mimicked protocol), that extension
follows this document.

## 1. Casing: snake_case, no exceptions

Every JSON key Kurra's API accepts or returns — request body, response
body, query parameter — is `snake_case`. This is non-negotiable and applies
uniformly in both directions; a request/response pair that disagrees on
casing is a bug, not a style choice.

This holds for request DTOs (`createTenantRequest`,
`createUpstreamCredentialRequest`, etc. all use explicit `json:"..."` tags)
and for responses too: domain types like
`tenancy.Tenant`, `auth.Token`, `usage.Counters`, `registries.Registry`, and
`upstreamcred.Credential` all carry `json:"snake_case"` tags on every
exported field, so `c.JSON(200, token)` serializes as
`{"id":"...","tenant_id":"...","created_at":"..."}`, not Go's PascalCase
default. Every other type that ever crosses `c.JSON` — across
`internal/api/` and every `enterprise/*/routes.go` — follows the same
rule: tags directly on the domain struct in the common case, or on a
dedicated response type in `internal/api` only when the wire shape must
genuinely diverge from the domain type (a field to omit, rename, or
compute) rather than as a default. `upstreamcred.Credential` vs
`upstreamcred.Resolved` is the existing precedent for "wire-safe type
without the sensitive field" — that separation is correct and should be
kept, just with tags added.

## 2. URL structure

- Resources are plural nouns: `/tenants`, `/tokens`,
  `/registries`, `/upstream-credentials`. No verbs in a path
  (`/tokens/revoke` is wrong; `DELETE /tokens/:token_id` is right).
  **Exception:** a check that performs a probe and changes nothing in the
  resource is a verb-shaped sub-path with `POST`, not a state change on
  the resource: `POST /upstream-credentials/:id/verify` (always `200` with
  an `ok` flag, `429` with `Retry-After` when repeated too fast). It is
  the only one; a change of state still uses `PATCH`/`DELETE`.
- Nest only to express real ownership, and stop at one level of nesting
  past the admin group's own `/tenants/:tenant_id` /
  `/organizations/:org_id`: `/tenants/:tenant_id/registries`, not
  `/tenants/:tenant_id/registries/:registry_id/credentials` — a credential
  belongs to a tenant (a mirror references it through a body field,
  `upstream_credential_id`), not to the registry's own path.
- A tenant-owned singleton with no natural collection uses a singular,
  unindexed path with `GET`/`PUT`/`DELETE` — `bucket.go`'s
  `/tenants/:tenant_id/bucket` is the model to copy for any future
  one-per-tenant resource (settings works the same way).
- Path parameters are `snake_case` too, matching the JSON body they
  correspond to: `:tenant_id`, `:token_id`,
  `:upstream_id`, `:credential_id`, `:org_id` — already the case
  throughout `router.go` and every `enterprise/*/routes.go` file.
- Query parameters are `snake_case`, same rule, no exceptions (a future
  `?created_before=` on a list endpoint, not `?createdBefore=`).

## 3. HTTP methods and status codes

| Method   | Use                                                                                              | Success status                                  |
| -------- | ------------------------------------------------------------------------------------------------ | ----------------------------------------------- |
| `GET`    | Read one resource or list a collection. Never mutates.                                           | `200`                                           |
| `POST`   | Create a resource with a server-generated id.                                                    | `201`, body is the created resource             |
| `PUT`    | Replace a singleton or an addressed resource wholesale. Idempotent.                              | `200` (returns the resource) or `204` (no body) |
| `DELETE` | Remove a resource. Idempotent.                                                                   | `204`, no body                                  |
| `PATCH`  | Partial update where the client cannot resend the whole resource, e.g. a write-only secret (`/upstream-credentials/:id`). Not a default. | `200` (returns the resource) |

Error statuses, and what each one means — pick the most specific one that
applies, don't default everything to `400`/`500`:

| Status | Code (see §4)                                 | When                                                                                                                                                                                                                                                                                                        |
| ------ | --------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `400`  | `bad_request`                                 | The request body isn't valid JSON, or is missing structurally (wrong content-type, unreadable body). Reserved for requests the server can't even parse.                                                                                                                                                     |
| `401`  | `unauthorized`                                | Missing, malformed, invalid, or revoked token.                                                                                                                                                                                                                                                              |
| `403`  | `forbidden` (or `quota_exceeded` — see below) | Authenticated, but not permitted: wrong tenant/org, insufficient role, IP not allowlisted, a plan/license limit reached.                                                                                                                                                                                    |
| `403`  | `no_tenant`                                   | A tenant route called from an organization session: someone with an organization role and no tenant, who may use only the organization's routes, their own account, and switching into a tenant.                                                                                                          |
| `404`  | `not_found`                                   | The addressed resource doesn't exist, or doesn't exist _for this caller_ (never leak cross-tenant existence — a resource in another tenant is a 404, not a 403, unless the path itself names the tenant, in which case §3's `SameTenant`-style check firing first as a 403 is correct).                     |
| `409`  | `conflict`                                    | The request is individually valid but collides with existing state — a hostname already claimed, a slug already taken.                                                                                                                                                                                      |
| `413`  | `bad_request`                                 | The request body is over the size limit for its endpoint (JSON bodies: 1 MiB, `api.DefaultJSONBodyLimit`). It keeps the `bad_request` code, so a client branches on the status; the message is the fixed "request body too large".                                                                          |
| `422`  | `validation_error`                            | The body parses as JSON but fails business validation — bad enum value (`role`, `scheme`, `ecosystem`), a required field left empty, an internally contradictory combination (`createCredentialRequest`'s "`upstream_id` required for docker/helm, forbidden otherwise" rule is a textbook 422, not a 400). |
| `424`  | `bucket_not_configured`                       | The request needs the tenant's storage and the tenant has no bucket configured. Every data path (fetch, publish, download) answers this way; the bucket resource itself (`GET .../bucket`) answers `404` with the same code. Not retriable: an admin must configure object storage.                         |
| `429`  | `rate_limited`                                | Per-tenant RPS/burst/concurrency limit hit — see §6, keep the existing `Retry-After`/`X-RateLimit-*` headers.                                                                                                                                                                                               |
| `500`  | `internal_error`                              | An unexpected server-side failure (DB error, bug). Message is always the generic string below — never a raw `err.Error()`.                                                                                                                                                                                  |
| `501`  | `not_implemented`                             | The deployment's configuration can't perform the operation (a storage backend without prefix delete, say). Not for bugs or transient failures.                                                                                                                                                              |
| `502`  | `bad_gateway`                                 | Kurra acting as a gateway and the upstream registry failed, timed out, or returned something Kurra can't parse.                                                                                                                                                                                             |
| `503`  | `internal_error`                              | A plan-limited write (tenant, mirror or seat) waited longer than its lock timeout behind other writes to the same organization or tenant. Retriable; carries `Retry-After`. Written by `WriteLimitError`.                                                                                                  |

Splitting `400` (unparseable JSON) from `422` (parses fine, but e.g. `role`
isn't one of the four valid values) lets a client tell "you sent garbage"
apart from "you sent a well-formed but invalid request" — which is exactly
the distinction a validation-error `details` array (§4) exists to carry.

A JSON body is read with `api.BindJSON` (or `api.BindJSONErr` when the handler writes its own error or records an outcome), never `c.ShouldBindJSON`; the lint step enforces it. Reading a body also starts a 30-second read deadline. A body that stalls past it surfaces as an unreadable body and is a `400`, not a `408`.

`403` for a licensing/quota limit (`createOrgTenantHandler`'s
`MaxTenants`, `effectiveMaxMirrors`'s `MaxMirrors`) should carry the specific
`quota_exceeded` code, not the generic `forbidden` one — same status,
different machine-readable code, so a client (or Kurra's own future
billing UI) can distinguish "you can't do this" from "you can't do this
_yet_, upgrade to."

A numeric limit (tenants, mirrors, seats, bounded lists) is enforced in the
store, in the same transaction as the write, through `internal/planlimit`:
a handler resolves the effective ceiling, passes it to the store's
`*WithinLimit` method and maps the error with `WriteLimitError`. It never
counts and then writes, which races. Restoring a removed tenant or mirror
counts against the limit like creating one. For a mirror the state and
retention checks come first, so a restore past retention is a `409` even when
the tenant is full.

A custom-role write that would grant permissions the caller does not hold
is a `403` with the dedicated `permission_escalation` code (one `details`
entry per offending key: `field: "permissions"`, `message: "<key>"`), so a
client can point at the permission picker rather than show a generic
forbidden.

Member management (`/tenants/:tenant_id/users`, `/invites`) follows these
rules, all enforced by the server rather than the client:

- **Last admin.** A role change or removal that would leave the tenant with
  no holder of the system `admin` role is a `409 conflict` with one `details`
  entry (`field: "user_id"`). It is checked under a row lock on the tenant's
  admin memberships, so two concurrent demotions cannot both succeed.
- **Escalation.** A caller may not grant a role (invite, create-user with a
  `role`, role change) whose permissions include any the caller does not hold,
  and may not change or remove a member whose _current_ role has permissions
  the caller lacks: `403 permission_escalation`, one `details` entry per
  offending key. Holders of the system `admin` role are exempt.
- **Seat limit.** `max_members` (the organization's setting, overridden by a
  license limit; unset or `0` means unlimited) caps distinct members across
  the organization's tenants plus live invites. Adding a person who is not yet
  in any tenant of the organization, or creating an invite, past the cap is
  `403 quota_exceeded`. A live invite holds its seat, so consuming it needs
  no further check. `GET .../entitlements` reports `max_members` and
  `member_count`.
- **Existing member.** `POST .../users` for an email that is already a member
  of the tenant is `409 conflict` (field `email`), not a silent `201`.
- **Live access.** Removing a member revokes their browser sessions and API
  tokens in that tenant in the same transaction (never another tenant's).
  Sessions resolve the role from the membership on every request, so a role
  change needs no session action; API tokens snapshot a role at creation, so a
  role change revokes the member's tokens in the tenant that carry permissions
  the new role lacks. The audit events record the revoked counts.

The organization's tenant lifecycle (`/organizations/:org_id/tenants`) follows
these rules:

- **Names and slugs.** A tenant name is trimmed, required and at most 80
  characters (`422`, field `name`), on create and on rename. On create `slug`
  is optional: omitted, the server derives it from the name plus a random
  suffix; given, it must be lowercase letters, digits and inner hyphens, at
  most 63 characters (`422`, field `slug`). A slug that another tenant already
  uses is `409 conflict` (field `slug`). A deleted tenant keeps its slug until
  it is purged, so that holds for deleted tenants too; when the deleted tenant
  is in the caller's organization the details entry names it by id.
- **Own tenant.** `DELETE` of the tenant the caller is currently working in
  (a session signed in to it, or a token minted in it) is `409 conflict`
  (field `tenant_id`); a principal with no tenant binding may delete any
  tenant of its organization.
- **List.** `GET` carries `member_count`, `registry_count` and `token_count`
  per tenant and `meta.total`; `include_deleted=true` adds removed tenants
  with `deleted_at`. A server without them omits the fields, so a client
  detects support from the response.
- **Creator access.** `grant_creator` (a system role) on create and restore adds
  the calling person to the tenant under the escalation and seat-limit rules
  above; the response echoes `creator_role`. It is all or nothing: on failure
  no tenant is created (or the restored tenant stays deleted).
- **Restore.** `POST .../tenants/:tenant_id/restore` brings a soft-deleted
  tenant back (`404` if unknown or not deleted, `409` if its purge has
  started, `403 quota_exceeded` past the tenant limit). Deleted rows are
  kept, so the tenant, registries and artifacts return; access does not: tokens
  and sessions are revoked and memberships and pending invites removed, so it
  must be granted again. A deleted tenant is kept until it is purged, however
  long that is, and its mirrors and hosted registries answer `404`.
- **Purge.** `POST .../tenants/:tenant_id/purge` (`org_tenants:write`) starts
  the permanent deletion of a soft-deleted tenant: the objects its registries
  hold in storage, then the tenant and every row that belongs to it. Audit
  events stay. It frees the slug. A live tenant is `409`, an unknown one `404`,
  storage that cannot delete by prefix `501` (before anything changes). It is
  asynchronous, because a large tenant outlasts any connection: the request
  marks the tenant and answers `202` with `purge_started_at`, and a background
  job does the deleting. From the mark the tenant cannot be restored. Clients
  poll the tenant list with `include_deleted=true`: `purge_started_at` is set
  while the purge runs and the tenant is gone when it has finished. A scheduled
  run of the job resumes a purge that failed or was interrupted, and asking
  again is harmless. The tenant's own bucket is not touched, only the objects
  kurra put there.

A `409` for "still referenced" (deleting an upstream credential that
registries use) carries one `details` entry per referencing registry
(`field: "registry_id"`, `message: "<id>"`). The envelope has no other
structured field (§4), so the states of those registries are not in the
error: they are on the credential itself (`registries: [{id, state}]`).

## 4. Error response body

Every non-2xx response from an endpoint in scope returns this shape:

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

- `code` is a small, stable, `snake_case` vocabulary a client can safely
  `switch` on — the table in §3 is the full list; don't mint a new one per
  endpoint. A handler-specific reason belongs in `message` and/or
  `details`, not in a proliferating set of codes.
- `message` is a human-readable sentence, safe to show a person, no
  trailing period — consistent across every handler in scope. For
  `internal_error`, `message` is
  always the fixed string `"internal error"` — the real cause goes to the
  server-side log (`internal/audit`, or `log` in the handler), never to
  the client.
- `details` is optional, present only for `422 validation_error` responses
  with more than one field at fault or where naming the field matters;
  omit it (don't send `"details": []`) when there's nothing to add beyond
  `message`.
- No top-level `error` string _and_ a separate `message` field, no
  inconsistent key ordering, no endpoint-specific error shape — one Go
  type, shared by every handler in scope:

```go
// internal/api/errors.go
type fieldError struct {
    Field   string `json:"field"`
    Message string `json:"message"`
}

type apiError struct {
    Code    string       `json:"code"`
    Message string       `json:"message"`
    Details []fieldError `json:"details,omitempty"`
}

// errorEnvelope is the actual response body shape — apiError wrapped
// under "error" — and what @Failure annotations reference (§10).
type errorEnvelope struct {
    Error apiError `json:"error"`
}

// writeError replaces c.String for every handler in scope.
func writeError(c *gin.Context, status int, code, message string, details ...fieldError) {
    c.JSON(status, gin.H{"error": apiError{Code: code, Message: message, Details: details}})
    c.Abort()
}
```

## 5. Success response body

- A single resource (`GET`/`POST`/`PUT` on one item) returns that resource
  as the bare JSON body — no `{"data": {...}}` wrapper. This matches
  today's `c.JSON(http.StatusCreated, token)` and isn't worth changing.
- A collection (`GET` on a list route) returns `{"data": [...]}`, not a
  bare array — even today, with no pagination yet. Committing to the
  envelope now means adding `meta` (cursor, total count, whatever
  pagination needs) later is additive, not a breaking reshape of every
  existing list endpoint. `listUpstreamsHandler`/`listCredentialsHandler`
  and every other list handler already do this — a bare array is the one
  thing no future list handler should introduce.
- `204 No Content` responses have no body at all — `c.AbortWithStatus`
  already does this correctly (`revokeTokenHandler`,
  `putOrgSettingsHandler`, `deleteUpstreamHandler`, ...); keep using it
  rather than `c.JSON(204, gin.H{})`.

## 6. Field conventions

- **IDs** are opaque strings. Every tenant-scoped table already uses
  Postgres `uuid DEFAULT gen_random_uuid()` (see
  `internal/db/migrations/20260827120000_core.tx.up.sql`) — keep treating
  the value as an opaque string on the wire, not a UUID-typed field a
  client is allowed to parse structurally. Never expose an internal
  sequential id (`usage_daily_counters.id` is `bigserial` and correctly
  has no `ID` field at all on `usage.Counters` — that's the model to
  follow, not the exception).
- **Timestamps** are `created_at`/`updated_at` (never `createdAt`,
  `created`, or `created_ts`), RFC 3339, UTC, e.g.
  `"2026-09-01T12:00:00Z"`. Go's default `time.Time` JSON marshaling
  already produces this — just make sure the field has the right tag.
- **Secrets are write-only.** A field like `upstreamcred.Resolved`'s
  decrypted secret is accepted on create/update requests and never
  appears in any response, ever — `upstreamcred.Credential` already omits it
  by having a separate type; keep that pattern for any future
  secret-bearing resource rather than a same-type field with
  `json:"-"` that's easy to accidentally reverse.
- **Enums** are lowercase `snake_case` strings on the wire
  (`"security_manager"`, `"bearer"`) — not the Go constant
  name, not an integer. `tenancy.Role`/`createUpstreamCredentialRequest.Scheme`
  already do this correctly; keep it the default for any new enum-shaped
  field.
  **Exception:** a permission key (`GET /permissions`, and the
  `permissions` array on a role from `/tenants/:tenant_id/roles`) is
  `resource:action` — colon-separated, not underscore-separated
  (`"credentials:write"`, `"oci_images:read"`, `"registries:hard_delete"`):
  the colon separates the resource from the action, so neither half has to
  give up its own underscores. The full catalog is
  `internal/rbac/catalog.go`. This is a deliberately narrow, named
  exception for exactly this one field shape, the same kind of carve-out
  `/artifacts/lookup`'s verb-shaped path gets — not precedent for
  underscore-vs-colon casing anywhere else.
- **Omit, don't null.** Use `omitempty` for optional fields
  (`createTokenRequest.user_id` already does this) so an absent
  value is simply missing from the JSON, not present as `null`. Reserve an
  explicit `null` for a field where "explicitly cleared" is a real,
  distinct state from "not provided."
- **Exploit likelihood (`epss`).** `probability` and `percentile` are the raw
  0 to 1 numbers from the FIRST.org EPSS feed. `tier` is computed by kurra from
  the probability alone, lower bound inclusive: `very_high` (0.90 or more),
  `high` (0.50 or more), `moderate` (0.20 or more), `low` (0.05 or more),
  `very_low`. The tier names follow the NIST SP 800-30 likelihood vocabulary,
  but the percentage is EPSS's own estimate of exploitation in the next 30
  days, not NIST's qualitative description, and the tiers are not validated
  probabilities. A tier says how likely, never how bad: severity stays CVSS's.
  The cut points are kurra's own choice, not FIRST's. They come from a backtest
  of EPSS scores against CISA KEV additions in the following 30 days (15
  non-overlapping windows of the v2025.03.14 model, 179 KEV events, and 4
  windows of v2026.06.15, 56 events): the observed rate over the base rate
  rose steadily with the score (about 34x at 0.90 or more, 10x for 0.50 to
  0.89, 3x for 0.20 to 0.49, 1.6x for 0.05 to 0.19, 0.6x below 0.05). KEV is a
  narrow proxy for exploitation, and a low score is not safe: over half of KEV
  additions scored under 0.05. Absolute cut points can also shift when FIRST
  changes the model (the share of CVEs at 0.5 or more roughly halved at the
  2026-06-15 model). An advisory with no CVE, or one the feed does not score,
  omits `epss` entirely; a missing score is never reported as zero.
- **Known exploited (`kev`).** CISA's Known Exploited Vulnerabilities catalogue
  lists CVEs it has seen exploited in the wild. A detail advisory's `kev` is
  the entries for its CVEs, ransomware-linked first and then the earliest
  listed, at most five; a list row carries one `worst_kev` (chosen over **all**
  of the row's advisories, not only the listed ones), `kev_count` (how many of
  its advisories have an entry) and `kev_ransomware`, and its listed advisories
  carry no KEV field. The fields are a separate signal from `epss`, never folded
  into the tier: the two name their own CVE and can name different ones. The
  facts are CISA's own: `date_added` is when CISA listed the CVE, `due_date` is
  CISA's remediation due date for US federal civilian agencies and no one else's
  deadline, and `reference_urls` are links from the catalogue's notes, some
  CISA's and the rest other sites'. **Absence is not evidence of safety.** The
  catalogue is a floor: an advisory is matched by CVE id, so one with no CVE id
  cannot be matched, and a row none of whose advisories resolved to a CVE omits
  `kev_count` rather than reporting `0` ("checked, none"). When the catalogue is
  unavailable, or a lookup fails, every KEV field is omitted and so are
  `kev_as_of` and `kev_synced_at`; `kev_as_of` is the UTC date of the catalogue
  release and `kev_synced_at` when it was last confirmed current.

## 7. Rate-limit and retry headers

Already established by `ratelimit_middleware.go` and correct — keep it:
`Retry-After` (seconds, integer) plus `X-RateLimit-Limit` /
`X-RateLimit-Remaining` on a `429`. Don't introduce the no-prefix
`RateLimit-*` draft headers alongside these; one convention only.

## 8. Versioning

The `/api/v1` prefix is the version. A backward-incompatible change
(removing/renaming a field, changing a field's type or meaning, tightening
validation in a way that rejects previously-valid requests) requires a new
`/api/v2` prefix for the affected routes, not a silent breaking change
under `v1`. Adding a new optional field, a new endpoint, or a new enum
value is additive and doesn't need a version bump.

## 9. Pagination and filtering (for the next list endpoint)

No endpoint needs this yet — every list today is naturally small
(a tenant's own registries/credentials). The first one that doesn't stay
small (`GET .../usage` growing per-day rows, for instance) adopts this
shape rather than inventing its own:

- Cursor-based, not page-number-based: `?cursor=<opaque>&limit=<n>`,
  default and max `limit` chosen per endpoint and documented in its
  Swagger comment.
- Response `meta` sits alongside `data` (§5): `{"data": [...], "meta":
{"next_cursor": "...", "has_more": true}}`. `next_cursor` is absent
  (not `null`) when there's no next page.
- Filtering and sorting use plain query params named after the field
  they act on — `?ecosystem=npm`, `?sort=created_at`, `?order=desc` — not
  a single opaque `filter=` query DSL.
- `GET /upstream-credentials` is the worked example: `q` (literal,
  case-insensitive substring), `scheme` (repeatable or comma list, `422` on
  an unknown value), keyset `(name, id)`; with neither `limit` nor `cursor`
  it returns the whole list (capped at 1000) and `meta.total` (the filtered
  count) is always present.
- `GET /tenants/:tenant_id/users` is the second: `q` (substring of the email),
  `role` and `activity` (repeatable or comma list, `422` on an unknown value),
  `sort` (`email`, `role`, `created_at`, `last_active_at`) and `dir`, keyset
  paging on `(sort key, id)` with NULLs last for `last_active_at`. A cursor is
  bound to the `sort` and `dir` it was issued for.

## 10. Documentation

Every handler's `@Success`/`@Failure` swaggo annotations must reflect this
document once a handler is migrated to it — `@Failure 400 {string} string
"invalid request body"` is itself an instance of the inconsistency this
document exists to remove. The annotation should reference the response's
actual wire shape — `apiError` wrapped under an `"error"` key by
`writeError`, not the bare object — via the shared envelope type:
`@Failure 422 {object} errorEnvelope "validation_error"`.

The web console's types are generated from the spec (`make openapi-gen`, then `make webnew-api-gen`), so the struct tags
of a response type are its client contract:

- A field with no `omitempty` is **required** in the spec and in the client, so it must be on the wire every time. A
  nil slice or map still serializes as `null`: fill it with an empty one.
- `omitempty` makes it optional. Use it only for a value that is genuinely absent.
- A pointer without `omitempty` is `null` when unset. Say so with `extensions:"x-nullable"`.
- A string type that has constants but also takes other values (a role is a system role's name or a custom one) needs
  `swaggertype:"string"`, or the spec turns the constants into the only allowed values.
- A request struct is documented with the same rule, so a request field the handler does not require should carry
  `omitempty`.

## Compliance checklist (new or changed endpoint)

- [ ] Every JSON key, request and response, is `snake_case`.
- [ ] Path/query params are `snake_case`.
- [ ] Response is the bare resource (single) or `{"data": [...]}`
      (collection) — never a bare array.
- [ ] Every non-2xx response uses `writeError`/the shared `apiError` body,
      with a code from §3's table.
- [ ] Status code matches §3's table — `422` for validation, not `400`;
      `403`+`quota_exceeded` for a plan/license limit, not a bare `forbidden`.
- [ ] A request body is read through `api.BindJSON`/`api.BindJSONErr`/`api.LimitBody`, so it has a size limit and a read deadline.
- [ ] Secrets never appear in a response, including on the create call
      that just set them.
- [ ] Timestamps are `created_at`/`updated_at`, RFC 3339 UTC.
- [ ] Swagger annotations match the actual response/error types.
- [ ] Response struct tags say what is always present, optional and nullable (§10), and the spec and the web
      console's generated types are regenerated.
