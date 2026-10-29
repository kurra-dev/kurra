# Maven: API reference

## Wire protocol

Every route is under `/maven/{slug}/`, where `{slug}` is the slug of one of the
tenant's Maven registries; `{path}` is the Maven 2 layout path below it. An
unknown or removed slug is a 404, and so is every unprefixed path. Errors are
plain text. The 401 of every route carries `WWW-Authenticate: Basic realm="kurra"`;
the credential is the Basic password (any username), a Bearer header, or the user
name of a Basic header with an empty password.

| Method | Path | Registry | Notes |
|---|---|---|---|
| `GET` | `/maven/{slug}/{path}` | both | Mirror: `maven-metadata.xml` (and `maven-metadata.xml.*`, any depth) and `.meta/` files live-proxied unmodified (served stale when the upstream is down or throttling), everything else cache-through, all from the registry's own upstream URL and credential; 400 for an unsafe or malformed path, 403 for a group or artifact a hosted registry reserves or ever held (also when a copy is cached), 404 (or 410) for what the upstream does not have, 429 or 503 with `Retry-After` while the upstream is throttling and no copy exists, 502 for another upstream failure, an upstream 401 or 403, or an upstream credential that cannot be resolved. Hosted: a file, a checksum of it (`.sha1`, `.md5`, `.sha256`, `.sha512`) or the generated `maven-metadata.xml`; 404 for anything it does not have, including a version that is still staged or was removed and `.meta/prefixes.txt`; 502 when storage fails. Never reaches an upstream. On both kinds a `GET` of a jar or other artifact file is `307` to a presigned storage URL when the registry's delivery mode is `redirect`, the file is at least `KURRA_REDIRECT_MIN_BYTES` and the store can presign; otherwise streamed. Checksums, `.asc`, POMs and `maven-metadata.xml` are always streamed. |
| `HEAD` | `/maven/{slug}/{path}` | both | The status and headers of the same `GET`, without the body. Hosted: a file's HEAD checks that its object is in storage. Mirror: the same checks and refusals as `GET`; a cached file is answered from storage (`Content-Length`, `Last-Modified`, `Accept-Ranges`), a file not cached from a HEAD to the upstream (its `Content-Length`; nothing is downloaded or cached; 404 or 410 as the upstream answers). An upstream that does not answer HEAD, or a signature or attestation policy in force, makes it fetch and cache the file as `GET` would. Metadata and `.meta/` files are answered from the live copy `GET` serves. |
| `PUT` | `/maven/{slug}/{path}` | hosted | A deploy: a file, a checksum sidecar, a signature, a Sigstore bundle or `maven-metadata.xml`. `maven:publish`. 201, 400, 401, 403, 404, 409, 413, 424, 502, 503. A mirror answers 405 with `Allow: GET, HEAD`. |
| `POST`, `PATCH`, `DELETE` | `/maven/{slug}/{path}` | both | 405 with `Allow` (`GET, HEAD, PUT` on a hosted registry, where the attempt is audited; `GET, HEAD` on a mirror, where a token without `maven:publish` gets 403 instead). Nothing changes. |

A hosted file is served with `Content-Length`, `Content-Type` by extension, a
strong `ETag` (its sha256), `Last-Modified`, `Accept-Ranges: bytes`, `Cache-Control:
private` and `x-checksum-sha1`, `x-checksum-md5`, `x-checksum-sha256` and
`x-checksum-sha512` headers. `If-None-Match` and `If-Modified-Since` answer 304;
`Range` and `If-Range` answer 206 (or 416 for a range outside the file). The
generated metadata carries the same checksum headers, a strong `ETag` (the digest
of the document), `Last-Modified` from its `lastUpdated` and `Cache-Control:
private, no-cache`, and answers conditional requests the same way; each checksum
of a file or of the metadata has a tag of its own. See
[the README](README.md#reading-validators-and-ranges).

The status of a deploy tells the client what to do:

| Status | Meaning |
|---|---|
| 201 | Stored (or identical to what is stored), or a sidecar or metadata document accepted. |
| 400 | Not a layout path, a file not named for its directory, a version the registry's `version_policy` refuses, a checksum that is malformed or does not match, malformed or mismatched `maven-metadata.xml`, a snapshot build with no files, a version a signature policy refuses, or a signature that does not verify on an available version. |
| 403 | The token lacks `maven:publish`, or strict mode is on and no reservation of the registry covers the groupId. The attempt is audited either way. |
| 409 | Different bytes at a path of an available version, a removed version, a staged version held by another principal, or an artifact a Maven mirror of the tenant already serves and that has no shadow override (the text names the mirror). |
| 413 | A body past its limit. |
| 424 | The tenant has no storage bucket. |
| 503 | Another deploy of the same file is in flight, or this one took too long; `Retry-After: 5`. |

## Admin API

`/api/v1/tenants/{tenantID}/registries` creates, lists and removes registries
(`{"ecosystem":"maven","kind":"hosted","slug":"releases","settings":{"version_policy":"release","signature_policy":"verify"}}`;
the slug is permanent). `version_policy` is `release`, `snapshot` or `mixed` and
`signature_policy` is `verify` or `require`; both are for hosted registries only.

| Method | Path | Notes |
|---|---|---|
| `DELETE` | `/api/v1/tenants/{tenantID}/registries/{registryID}/maven-packages/{groupId}/{artifactId}/{version}` | Remove a version of a hosted registry. `maven:delete`; audited, a refusal included. 204; 403, 404 (no such deployed version), 409 (a mirror). A release turns removed with a permanent tombstone and its content is kept until a purge; a snapshot is deleted. |
| `POST` | `/api/v1/tenants/{tenantID}/registries/{registryID}/maven-packages/{groupId}/{artifactId}/{version}:promote` | Make a staged version available. `registries:admin`. 200 `{"group_id","artifact_id","version","state"}`; 400 (the signature policy refuses it), 403, 404, 409 (a mirror, a removed version, files still being written). |
| `POST` | `/api/v1/tenants/{tenantID}/registries/{registryID}/maven-packages/{groupId}/{artifactId}/{version}:restore` | Return a removed release within the registry's `retention_days` and clear its tombstone. `registries:admin`. 200 with the same body, state `ready`; 403, 404, 409 (a mirror, not removed, retention ended, purged). |
| `POST` | `/api/v1/tenants/{tenantID}/registries/{registryID}/maven-packages/{groupId}/{artifactId}/{version}:purge` | Irreversibly purge a removed release: a permanent purged tombstone, and its objects no other live file uses are deleted. Repeatable; allowed on a removed registry. `registries:hard_delete`. 200 with the same body, state `purged`; 403, 404, 409 (a mirror, not removed). |

`groupId` and `artifactId` are the literal coordinates, and `version` the literal
version directory.

## Namespace admin API

Under `/api/v1/tenants/{tenant_id}`, all needing `registries:admin` (shared with
the other ecosystems; see the swagger for the full schemas and the README's
[Namespace and trust](README.md#namespace-and-trust) for the rules). A
reservation is a groupId prefix of whole dot-separated segments, compared
case-insensitively (`org.acme` covers `org.acme` and `org.acme.*`). Names of
artifacts are `groupId:artifactId`.

| Method | Path | What it does |
|---|---|---|
| `POST` | `/registries/{registry_id}/reservations` | Reserves a groupId prefix. `409` when it overlaps an existing reservation of the organisation or covers a group another hosted registry of the tenant holds (of any tenant, for an organization-wide reservation); `422` for an invalid prefix, or for `shadow_public_override` (which needs an exact name, and a prefix is never exact). The `201` body carries a `public_prefix` warning, since a prefix is not checked against the mirrors' upstreams. |
| `PATCH` | `/registries/{registry_id}` | `{"strict_mode": false}` turns strict mode off or on. |
| `PUT` | `/shadow-overrides` | `{"ecosystem": "maven", "name": "org.acme:billing"}`: records the override for the exact artifact (who and when), idempotent. |
| `GET` | `/shadow-overrides?ecosystem=maven` | Lists the tenant's overrides. |
| `DELETE` | `/shadow-overrides?ecosystem=maven&name=org.acme:billing` | Removes one; `404` if there is none. |
| `GET` | `/ever-hosted?ecosystem=maven` | Lists the artifacts ever deployed (lowercase `groupId:artifactId`). |
| `DELETE` | `/ever-hosted?ecosystem=maven&name=org.acme:billing[&confirm=true]` | Releases an artifact: `204` when every version is purged (or with `confirm=true`), `409` otherwise. |

The shared credentials and signing-key endpoints apply as for every ecosystem
(see [auth.md](auth.md)); a hosted registry's public keys are
`/api/v1/tenants/{tenantID}/registries/{registryID}/signing-keys`.
