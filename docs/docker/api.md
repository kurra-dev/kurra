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
| `POST`/`PUT`/`PATCH`/`DELETE` | everything else | Mirror: `405` `UNSUPPORTED`, nothing written. Hosted: `DELETE` of a manifest or blob is `405` for now. |

`{repo}` is the full repository path (for example `library/alpine` or
`team/app`): arbitrary depth, since repository names can contain slashes.
Errors use the spec's `{"errors":[{"code","message","detail"}]}` body.
