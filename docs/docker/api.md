# Docker / OCI: API reference

Removal, restore, purge, the retention period and garbage collection are
explained in [Removing and collecting hosted content](README.md#removing-and-collecting-hosted-content).

## Admin API

Docker registries are created and managed with the registries API, under
`/api/v1/tenants/{tenantID}`:

| Method | Path | Notes |
|---|---|---|
| `POST` | `/registries` | `{"ecosystem":"docker","kind":"mirror"|"hosted","slug", "display_name", "upstream_url" (mirrors), "upstream_credential_id" (optional)}`. The response carries the registry's `hostname`. |
| `GET`/`PATCH` | `/registries[/{id}]` | List, read, rename, change a mirror's upstream, credential or `settings` (`blob_fetch_mode`: `cache_first`; the retired `direct` is still accepted and reported as `cache_first`; hosted registries take `gc_grace_hours` and `untagged_retention_days`). The slug, kind and hostname never change. A Docker Hub mirror without a credential reports `credential_recommended: true`. |
| `DELETE` | `/registries/{id}` | Soft delete: the registry is a `404` at once and can be restored until its retention period ends. |
| `POST` | `/registries/{id}/restore`, `/registries/{id}/purge` | Restore a removed registry; purge deletes its objects and metadata rows for good. |
| `POST` | `/registries/{id}/docker-images/remove` | `oci:delete`. `{"repository", "reference" (digest or tag; empty = every live manifest of the repository), "reason"}`. Soft-removes the manifest with its tags: `404` at once by tag and digest, the digest tombstoned. Result `{"repository","state":"removed","digests":[...]}`. `404` when nothing live matches, `422` for a bad name or reference, `409` on a mirror. Not license gated. |
| `POST` | `/registries/{id}/docker-images/restore` | `registries:admin`. `{"repository", "digest"}`. Brings a removed image back with its tags within the registry's `retention_days` and clears its tombstone. `409` when it is not removed, was purged, is past retention or a layer or index child was deleted since; `404` when there is no such image. Not license gated. |
| `POST` | `/registries/{id}/docker-images/purge` | `registries:hard_delete`. `{"repository", "digest" (empty = every removed manifest of the repository)}`. Deletes removed images for good and keeps their tombstones for ever. `409` for a live image, `404` when nothing is removed. Not license gated; works on a removed registry. |
| `POST` | `/registries/{id}/reservations` | `registries:admin`. `{"pattern"}` is a repository-name prefix on path-segment boundaries (`team`). `409` when it overlaps a reservation of the organization or covers a repository another hosted registry of the tenant holds (of any tenant, for an organization-wide reservation). The `201` carries a `public_prefix` warning (audited); there is no probe and `shadow_public_override` is `422`. |
| `GET` | `/registries/{id}/reservations` | `registries:admin`. The registry's reservations and its `strict_mode`. |
| `DELETE` | `/registries/{id}/reservations/{reservation_id}` | `registries:admin`. Not license gated. |
| `PATCH` | `/registries/{id}` | `{"strict_mode": true|false}` on a hosted registry, `registries:admin`. Strict mode is on by default. |
| `GET`/`DELETE` | `/ever-hosted?ecosystem=docker[&name=&confirm=]` | `registries:admin`. Lists the repositories ever pushed to a hosted registry of the tenant, or releases one: `409` while a manifest of it remains unless `confirm=true`. Not license gated. |
| `POST` | `/upstream-credentials` | A shared upstream credential a mirror references; secrets are never returned. `allowed_upstreams` (required) lists the URL prefixes it may be sent to, and the mirror's `upstream_url` must lie at or below one. |

## Wire protocol (`Host` = `<slug>.<registry base domain>`)

Served at the root of the registry's host, for both kinds unless noted:

| Method | Path | Notes |
|---|---|---|
| `GET` | `/v2/` | Version probe. Needs a valid token of the registry's tenant, no pull or push permission. Unauthenticated: `401` with the bearer challenge. |
| `GET`/`POST` | `/v2/token` | Token exchange; see [auth.md](auth.md). |
| `GET` | `/v2/{repo}/tags/list` | Mirror: live-proxied with `n` and `last` forwarded and a kurra-relative `Link`; `n=0` is an empty list. Hosted: byte order, `n` and `last`, `Link` header. |
| `GET`/`HEAD` | `/v2/{repo}/manifests/{ref}` | Mirror: a tag is live-proxied and hashed (media type, digest and length on `HEAD` too), a digest is cached. Hosted: from the repository; `HEAD` answers the digest, media type and length. |
| `GET`/`HEAD` | `/v2/{repo}/blobs/{digest}` | Mirror and hosted: streamed with `Range` by default. `GET` is a `307` to a presigned storage URL when the registry's delivery mode is `redirect`, the blob is at least `KURRA_REDIRECT_MIN_BYTES` and the store can presign; `HEAD` is never redirected. See [Delivery mode](README.md#delivery-mode). |
| `POST` | `/v2/{repo}/blobs/uploads/` | Hosted: start an upload, a monolithic upload (`?digest=`) or a mount (`?mount=&from=`). |
| `GET`/`PATCH`/`PUT`/`DELETE` | `/v2/{repo}/blobs/uploads/{id}` | Hosted: status, chunk, finish (`?digest=`) and cancel of a resumable session (cancel needs `oci:publish`). |
| `PUT` | `/v2/{repo}/manifests/{ref}` | Hosted: referenced blobs and child manifests must exist in the repository. A digest removed from the repository (and not restored or cleaned up) is `409` `DENIED` with the digest in `detail`. |
| `GET` | `/v2/{repo}/referrers/{digest}` | Hosted: an image index of the manifests whose `subject` is the digest, oldest first, at most 1,000 per response; when more follow, `Link: <...>; rel="next"` names the next page (keeping `artifactType`). A page token the registry did not hand out is `400` `PAGINATION_NUMBER_INVALID`. Mirror: live-proxied with `artifactType`; an upstream `404` is passed on. |
| `DELETE` | `/v2/{repo}/manifests/{ref}` | Hosted: `202`. A digest removes the manifest from the repository together with every tag that points at it (a soft delete: `404` at once, the digest tombstoned, restorable by an administrator within the retention period); a tag removes only the tag. Unknown or already removed tag or digest is `404` `MANIFEST_UNKNOWN`, unknown repository `404` `NAME_UNKNOWN`. Needs `oci:delete`, not `oci:publish` or the license. The bytes stay in the bucket until the image is purged or collected. |
| `DELETE` | `/v2/{repo}/blobs/{digest}` | Hosted: `202` removes the repository's link to the blob; other repositories keep theirs. `409` `DENIED` while a live manifest linked in the repository names the blob as config or layer, with the manifest's digest in `detail`: delete the manifest first. Unlinked blob `404` `BLOB_UNKNOWN`. Needs `oci:delete`. The object is deleted by garbage collection once no repository links the digest. |
| `POST`/`PUT`/`PATCH`/`DELETE` | everything else | Mirror: `405` `UNSUPPORTED`, nothing written. |

With strict mode on (the default), every hosted write that names a repository
no reservation covers (`POST` of an upload, `PATCH`/`PUT` of a session and
`PUT` of a manifest) is `403` `DENIED` with a message naming the repository and
the fix, before anything is stored; `DELETE` is never refused for it. See
[Namespace and trust](README.md#namespace-and-trust).

Hosted limits: a blob over the registry's blob limit (50 GiB) and a manifest
over 4 MiB are `413` `SIZE_INVALID`, whether the body arrives in one request or
in chunks, and leave nothing in the bucket. Manifests of the OCI image and
index types and of the Docker schema 2 manifest and manifest list types are
accepted and served back with the media type they were pushed with; Docker
schema 1 is refused. The referrers API always answers `200` with an index for a
valid digest, so a client never needs the `sha256-<digest>` fallback tag, but
pushing one is an ordinary tag push and works. The `/v2/_catalog` listing is not
served.

`{repo}` is the full repository path (for example `library/alpine` or
`team/app`): arbitrary depth, since repository names can contain slashes.
Errors use the spec's `{"errors":[{"code","message","detail"}]}` body.
