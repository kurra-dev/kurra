# rpm: API reference

## Admin API

Under `/api/v1/tenants/{tenantID}`, Bearer auth + RBAC. Registries are
created through the shared registry API (`POST /registries`, ecosystem
`rpm`, kind `hosted` or `mirror`, optional `settings`); upstream
credentials through `/upstream-credentials` (each carries `allowed_upstreams`, the URL prefixes it may be sent to; a
mirror's `upstream_url` must lie at or below one).

| Method | Path | Permission | Notes |
|---|---|---|---|
| `POST` | `/registries/{registryID}/rpm-packages` | `rpm:publish` | Upload a package to a hosted registry (needs the hosted-registry license); see below. |
| `POST` | `/registries/{registryID}/rpm-packages/remove` | `rpm:delete` | Soft-remove a package; see below. Not license-gated. |
| `POST` | `/registries/{registryID}/rpm-packages/restore` | `registries:admin` | Bring a removed package back within the retention period. Not license-gated. |
| `POST` | `/registries/{registryID}/rpm-packages/purge` | `registries:hard_delete` | Delete a removed package's file for good. Not license-gated; allowed on a removed registry. |
| `GET` | `/registries/{registryID}/rpm/pending-repomd` | `rpm:publish` | The `repomd.xml` a registry with tenant signing is waiting to have signed. |
| `PUT` | `/registries/{registryID}/rpm/pending-repomd/signature` | `rpm:publish` | Upload its detached signature (needs the hosted-registry license). |
| `GET`/`POST` | `/registries/{registryID}/signing-keys` | `registries:admin` | List and register the public keys that package and `repomd.xml` signatures are verified against. Shared with every hosted ecosystem. |
| `POST` | `/registries/{registryID}/signing-keys/{keyID}/revoke` | `registries:admin` | Revoke a key: signatures made with it no longer verify. |

Registry `settings` for an RPM registry: `signing` (`none`, the default, or
`tenant`), hosted registries only.

### Upload a package

`POST /api/v1/tenants/{tenantID}/registries/{registryID}/rpm-packages`,
`multipart/form-data`, one field: `rpm` (the `.rpm` file). Everything else
(name, epoch, version, release, arch, summary, description, license,
vendor, packager, url, source rpm, build time, sizes, header range,
dependencies, files, changelog) is read from the file's own header; the
sha256 and size are computed server-side.

| Status | When |
|---|---|
| `201` | stored. Body `{ok, name, epoch, version, release, arch, filename, sha256, snapshot_revision, snapshot_state, warnings}`; `snapshot_state` is `active` (served), `pending` (tenant signing: waiting for a signature) or `stale` (the package is published but regenerating the repodata failed; the next read or upload retries); `warnings` is present when the package provides or obsoletes a name another hosted registry of the organization reserves, one entry `{kind: "reserved_capability", relation, capability, registry, reservation, message}` per name (`registry` and `reservation` are left out for another tenant's reservation) |
| `400` `bad_request` | missing or unreadable `rpm` field |
| `403` `forbidden` | the organization's license lacks the hosted-registry feature, the token lacks `rpm:publish`, or strict mode is on and no reservation of the registry covers the package name |
| `404` `not_found` | no such registry of this tenant |
| `409` `conflict` | the same name, version, release and architecture is published (whatever the epoch or bytes), was removed, or another upload of it is in progress (`Retry-After`); or the registry is a mirror; or a mirror of the tenant already lists a package of that name and no override was recorded |
| `413` | the file is over `KURRA_RPM_MAX_UPLOAD_BYTES` |
| `422` `validation_error` | not a valid rpm (malformed or hostile header), a source package, a name or architecture that is not valid, or a signature that does not verify against the registry's keys |
| `424` | the tenant has no storage bucket configured |

### Remove, restore and purge a package

`POST .../rpm-packages/remove`, `.../restore` and `.../purge`, JSON body
`{name, version, release, arch, epoch?, reason?}` (`epoch` defaults to 0 and
must match the stored one; `reason` is recorded on the removal tombstone).

| Status | When |
|---|---|
| `200` | done. Body `{name, epoch, version, release, arch, filename, state, warnings?}`; `state` is `removed`, `ready` or `purged`. On a registry with tenant signing `warnings` says the signed repodata changes only once the tenant signs the new snapshot |
| `400` `bad_request` | the body is not JSON |
| `403` `forbidden` | the token lacks `rpm:delete` (remove), `registries:admin` (restore) or `registries:hard_delete` (purge), or belongs to another tenant |
| `404` `not_found` | no such registry of this tenant (a removed registry too, except for a purge), or no such package, or a removal of a package that is not published |
| `409` `conflict` | restore: the package is not removed, was purged, or its retention period ended; purge: the package is still published; or the registry is a mirror |
| `422` `validation_error` | a name, version, release, architecture or epoch that is not valid |

See the README for what a removal changes for dnf and what tenant signing
adds.

### Sign the pending repomd.xml

With `signing: tenant`:

1. `GET .../rpm/pending-repomd` returns the pending `repomd.xml` (the exact
   bytes to sign) and `X-Kurra-Snapshot-Revision`. 404 if nothing waits.
2. Sign it with the key registered on the registry, for example
   `gpg --detach-sign --armor repomd.xml`.
3. `PUT .../rpm/pending-repomd/signature[?revision=N]` with the signature
   as the body (at most 64 KiB; armored or binary).

| Status | When |
|---|---|
| `200` `{ok, revision, state, signed_by}` | verified and activated |
| `400` | no body, or a `revision` that is not a positive whole number |
| `403` | not licensed, or the token lacks `rpm:publish` |
| `404` | no such registry, or nothing waits for a signature |
| `409` `conflict` | `stale_pending`: a newer upload replaced the repomd.xml that was signed (`revision` names another, or the signature verifies an older one); or the registry does not use tenant signing, or is a mirror |
| `413` | signature too large |
| `422` `validation_error` | the signature does not verify against any registered, unrevoked key |

## Wire protocol

`GET`/`HEAD /rpm/{slug}/{rest}`, where `rest` is an ordinary
repository-relative path. `..` in it, or an empty `rest`, is a 400.

For a hosted registry:

| `rest` | Notes |
|---|---|
| `repodata/repomd.xml` | The active snapshot, with an `ETag` (the sha256 of the document); `If-None-Match` answers 304. With tenant signing, a 404 until the first signature is accepted. |
| `repodata/repomd.xml.asc` | The signature the tenant uploaded for the active `repomd.xml`, byte for byte; 404 when it is not signed. |
| `repodata/repomd.xml.key` | The registry's registered, unrevoked public keys, armored; 404 when it has none. |
| `repodata/{sha256}-primary.xml.gz`, `-filelists.xml.gz`, `-other.xml.gz` | Generated metadata, named by the sha256 of the compressed bytes; immutable. |
| `Packages/{name}-{version}-{release}.{arch}.rpm` | The stored bytes; 404 if no such ready package (epoch ignored); 502 if the file is missing from storage. `GET` is `307` to a presigned storage URL when the registry's delivery mode is `redirect`, the file is at least `KURRA_REDIRECT_MIN_BYTES` and the store can presign; otherwise streamed. |

Anything else is a 404 (`unknown rpm route`).

For a mirror registry:

| `rest` shape | Cached? | Notes |
|---|---|---|
| `repodata/repomd.xml`, `repodata/repomd.xml.asc`, `repodata/repomd.xml.key` | no | Live-proxied, byte-for-byte, served stale when the upstream is down. The GPG trust root: never touched, never verified. |
| `repodata/{sha256}-{name}` (the checksum is 64 hex digits) | yes | Cache-through, stored only if the bytes hash to the checksum in the name; otherwise a 502 and nothing is stored. |
| any other file directly under `repodata/` (no sha256 in the name) | no | Live-proxied like `repomd.xml`: such a file can change in place. |
| `*.rpm`, `*.drpm` (e.g. `Packages/g/gpgverify-1-1.el9.noarch.rpm`) | yes | Cache-through, after the deny check below; `Name`/`Version` parsed from `name-version-release.arch.rpm` by splitting from the right (only `Name` may contain `-`). `307` to a presigned storage URL when the registry's delivery mode is `redirect`, the file is at least `KURRA_REDIRECT_MIN_BYTES` and the store can presign; otherwise streamed. |
| anything else, or a path with `..`, `\`, `%`, a space or an empty segment | no | 404, or 400 for the unsafe characters; the upstream is not contacted. |

A package a hosted registry of the organisation reserves, or the tenant has
ever hosted, is a `403` (plain text) before any cache or upstream access.
Names checked: the package name in the file name, and, from the repository's
package listing, the package's name, what it provides and what it obsoletes.
Repository metadata is never filtered. See the README.

Errors: an upstream `404`/`410` is a `404`; an upstream `401`/`403` or any
other failure is a `502`; an upstream `429`/`503` is answered with its
`Retry-After`; an unresolvable credential is a `502`; rpm disabled for the
tenant is a `403`.

`HEAD` on a mirror is a 405. An unknown or removed slug, and a slug of
another tenant, is a 404 (`registry not found`).
