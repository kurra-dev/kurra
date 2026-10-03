# Docker / OCI: API reference

## Admin API

Docker registries are created and managed with the registries API, under
`/api/v1/tenants/{tenantID}`:

| Method | Path | Notes |
|---|---|---|
| `POST` | `/registries` | `{"ecosystem":"docker","kind":"mirror"|"hosted","slug", "display_name", "upstream_url" (mirrors), "upstream_credential_id" (optional)}`. The response carries the registry's `hostname`. A hosted registry needs the hosted-registry license. |
| `GET`/`PATCH` | `/registries[/{id}]` | List, read, rename, change a mirror's upstream, credential or `settings` (`blob_fetch_mode`: `cache_first` or `direct`, audited). The slug, kind and hostname never change. A Docker Hub mirror without a credential reports `credential_recommended: true`. |
| `DELETE` | `/registries/{id}` | Soft delete: the registry is a `404` at once and can be restored until its retention period ends. |
| `POST` | `/registries/{id}/restore`, `/registries/{id}/purge` | Restore a removed registry; purge deletes its objects and metadata rows for good. |
| `POST` | `/upstream-credentials` | A shared upstream credential a mirror references; secrets are never returned. |

`POST /upstreams` no longer creates Docker mirrors (`422`); it remains for Helm
([docs/helm](../helm/api.md)).

## Wire protocol (`Host` = `<slug>.<registry base domain>`)

Served at the root of the registry's host, for both kinds unless noted:

| Method | Path | Notes |
|---|---|---|
| `GET` | `/v2/` | Version probe. Needs a valid token of the registry's tenant, no pull or push permission. Unauthenticated: `401` with the bearer challenge. |
| `GET`/`POST` | `/v2/token` | Token exchange; see [auth.md](auth.md). |
| `GET` | `/v2/{repo}/tags/list` | Mirror: live-proxied with `n` and `last` forwarded and a kurra-relative `Link`; `n=0` is an empty list. Hosted: byte order, `n` and `last`, `Link` header. |
| `GET`/`HEAD` | `/v2/{repo}/manifests/{ref}` | Mirror: a tag is live-proxied and hashed (media type, digest and length on `HEAD` too), a digest is cached. Hosted: from the repository; `HEAD` answers the digest, media type and length. |
| `GET`/`HEAD` | `/v2/{repo}/blobs/{digest}` | Mirror: `307` to a presigned URL when the store supports it, else proxied. Hosted: streamed with `Range`. |
| `POST` | `/v2/{repo}/blobs/uploads/` | Hosted: start an upload, a monolithic upload (`?digest=`) or a mount (`?mount=&from=`). |
| `GET`/`PATCH`/`PUT`/`DELETE` | `/v2/{repo}/blobs/uploads/{id}` | Hosted: status, chunk, finish (`?digest=`) and cancel of a resumable session. |
| `PUT` | `/v2/{repo}/manifests/{ref}` | Hosted: referenced blobs and child manifests must exist in the repository. |
| `GET` | `/v2/{repo}/referrers/{digest}` | Hosted: an image index of the manifests whose `subject` is the digest. Mirror: live-proxied with `artifactType`; an upstream `404` is passed on. |
| `DELETE` | `/v2/{repo}/manifests/{ref}` | Hosted: `202`. A digest unlinks the manifest from the repository together with every tag that points at it; a tag removes only the tag. Unknown tag or digest is `404` `MANIFEST_UNKNOWN`, unknown repository `404` `NAME_UNKNOWN`. Needs `oci:push`, not the license. Blobs and the manifest's bytes stay in the bucket. |
| `DELETE` | `/v2/{repo}/blobs/{digest}` | Hosted: `202` removes the repository's link to the blob; other repositories keep theirs. `409` `DENIED` while a manifest linked in the repository names the blob as config or layer, with the manifest's digest in `detail`: delete the manifest first. Unlinked blob `404` `BLOB_UNKNOWN`. |
| `POST`/`PUT`/`PATCH`/`DELETE` | everything else | Mirror: `405` `UNSUPPORTED`, nothing written. |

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
